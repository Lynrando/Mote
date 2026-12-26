import { test, expect, _electron as electron, type ElectronApplication, type Page } from '@playwright/test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createVisualAuditor } from './visualAudit';

// eslint-disable-next-line @typescript-eslint/no-require-imports
const electronExecutablePath = require('electron') as string;
const desktopRoot = path.resolve(__dirname, '..');

const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';

test.describe.serial('Mote Electron + Go Sidecar Full E2E Suite', () => {
  let app: ElectronApplication;
  let page: Page;
  let tmpRoot: string;
  let vaultDir: string;
  let userDataDir: string;
  let apiBaseUrl = '';
  let apiToken = '';
  const apiHeaders = (): Record<string, string> => (apiToken ? { 'X-Mote-Token': apiToken } : {});
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  const auditor = createVisualAuditor();

  test.beforeAll(async () => {
    tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'mote-e2e-'));
    vaultDir = path.join(tmpRoot, 'vault');
    userDataDir = path.join(tmpRoot, 'userdata');
    fs.mkdirSync(vaultDir, { recursive: true });
    fs.mkdirSync(userDataDir, { recursive: true });

    app = await electron.launch({
      executablePath: electronExecutablePath,
      args: [desktopRoot, `--data=${vaultDir}`, `--user-data-dir=${userDataDir}`],
      env: {
        ...process.env,
        MOTE_ALLOW_MULTI_INSTANCE: '1',
        MOTE_E2E: '1',
        MOTE_NO_UPDATE_CHECK: '1',
      },
    });

    page = await app.firstWindow();
    page.on('pageerror', (err) => {
      pageErrors.push(err.message || String(err));
    });
    page.on('console', (msg) => {
      if (msg.type() === 'error') {
        consoleErrors.push(msg.text());
      }
    });

    await page.waitForLoadState('domcontentloaded');
    // Fetch live sidecar base URL & per-launch session token directly from preload bridge
    const boot = await page.evaluate(async () => {
      return await (
        window as unknown as {
          moteDesktop: { getBootstrap: () => Promise<{ apiBaseUrl: string; apiToken: string; dataDir: string; sidecarPid: number | null }> };
        }
      ).moteDesktop.getBootstrap();
    });
    apiBaseUrl = boot.apiBaseUrl;
    apiToken = boot.apiToken;
    expect(apiBaseUrl).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
    expect(apiToken.length).toBeGreaterThanOrEqual(32);
    expect(boot.sidecarPid).toBeGreaterThan(0);

    // Security check: unauthenticated requests to Sidecar /api/v1/* must be rejected with 401
    const unauth = await fetch(`${apiBaseUrl}/api/v1/workspace`);
    expect(unauth.status).toBe(401);
  });

  test.afterAll(async () => {
    auditor.flushReport();
    if (app) {
      await app.close();
    }
    if (tmpRoot && fs.existsSync(tmpRoot)) {
      fs.rmSync(tmpRoot, { recursive: true, force: true });
    }
  });

  test('E2E-01: Cold boot, Go Sidecar health & 2-Step Onboarding flow', async () => {
    // Onboarding Step 1 should appear automatically on a brand-new vault
    await expect(page.getByRole('heading', { name: 'Mote' })).toBeVisible();

    // Switch theme card visually to Dark and back to Light
    await page.getByRole('button', { name: 'Dark' }).click();
    await expect(page.locator('html')).toHaveClass(/dark/);
    await auditor.auditFrame(page, 'onboarding-step1-dark');
    await page.getByRole('button', { name: 'Light' }).click();
    await expect(page.locator('html')).not.toHaveClass(/dark/);

    // Advance to Step 2
    await page.getByRole('button', { name: /Next/i }).click();
    await expect(page.getByRole('heading', { name: 'Bring your existing notes' })).toBeVisible();
    await auditor.auditFrame(page, 'onboarding-step2-light');

    // Complete onboarding (demo seed is enabled by default -> Home shows "Welcome to Mote" demo note)
    await page.getByRole('button', { name: /Get started/i }).click();
    await expect(page.getByRole('heading', { name: 'Bring your existing notes' })).toBeHidden();
    await expect(page.getByText('Welcome to Mote').first()).toBeVisible();
    await auditor.auditFrame(page, 'home-initial');

    // Verify Go sidecar persisted onboarding_completed=true
    const prefs = await page.evaluate(
      async ({ base, token }) => {
        const r = await fetch(`${base}/api/v1/ui-prefs`, { headers: { 'X-Mote-Token': token } });
        return await r.json();
      },
      { base: apiBaseUrl, token: apiToken },
    );
    expect(prefs.onboarding_completed).toBe(true);
  });

  test('E2E-02: Block Editor — Create, Type, Inline Math, Slash Callout, Tags & SQLite Persistence', async () => {
    // Create a note via shortcut Cmd/Ctrl+N
    await page.keyboard.press(`${MOD}+n`);
    const titleInput = page.locator('textarea[placeholder="Untitled"], input[placeholder="Untitled"]').first();
    await expect(titleInput).toBeVisible();

    await titleInput.fill('E2E Architecture Note');
    await titleInput.press('Enter');

    const prose = page.locator('.mote-prose');
    await prose.click();
    await page.keyboard.type('alpha beta alpha ');

    // Inline math InputRule ($...$) -> KaTeX rendering
    await page.keyboard.type('$E=mc^2$');
    await expect(prose.locator('.katex')).toBeVisible();

    // New line + Slash command (/callout)
    await page.keyboard.press('Enter');
    await page.keyboard.type('/callout');
    await expect(page.getByRole('button', { name: /Callout/i }).first()).toBeVisible();
    await auditor.auditFrame(page, 'editor-slash-menu');
    await page.keyboard.press('Enter');
    await page.keyboard.type('Callout content verified');

    // Add a tag chip
    await page.getByRole('button', { name: 'Tag', exact: true }).click();
    const tagInput = page.locator('input[placeholder="Tag name…"]');
    await tagInput.fill('e2e-tag');
    await auditor.auditFrame(page, 'editor-tag-selector');
    await tagInput.press('Enter');
    await expect(page.getByRole('button', { name: '#e2e-tag', exact: true })).toBeVisible();

    // Rich Link Preview, Open & Inline Edit (autolink -> click -> inspect -> edit text + URL)
    await prose.click();
    await page.keyboard.press('Enter');
    await page.keyboard.type('Visit https://example.com/docs ');
    const autoLink = prose.locator('a[href="https://example.com/docs"]');
    await expect(autoLink).toBeVisible();
    await autoLink.click();
    const linkInspector = page.getByTestId('editor-link-inspector');
    await expect(linkInspector).toBeVisible();
    await expect(linkInspector).toContainText('example.com');
    await auditor.auditFrame(page, 'editor-link-preview', { clipSelector: '[data-testid="editor-link-inspector"]' });
    await linkInspector.getByRole('button', { name: 'Edit link' }).click();
    await linkInspector.getByLabel('Link text').fill('Example Guide');
    await linkInspector.getByLabel('Link URL').fill('https://example.com/guide');
    await auditor.auditFrame(page, 'editor-link-inline-edit', { clipSelector: '[data-testid="editor-link-inspector"]' });
    await linkInspector.getByRole('button', { name: 'Save' }).click();
    const editedLink = prose.locator('a[href="https://example.com/guide"]');
    await expect(editedLink).toBeVisible();
    await expect(editedLink).toHaveText('Example Guide');

    // Force immediate save (Cmd/Ctrl+S) and verify persisted in Go SQLite sidecar
    await page.keyboard.press(`${MOD}+s`);
    await expect
      .poll(async () => {
        const res = await fetch(`${apiBaseUrl}/api/v1/workspace`, { headers: apiHeaders() });
        const ws = (await res.json()) as { notes: Array<{ title: string; tags: string[] }> };
        const note = ws.notes.find((n) => n.title === 'E2E Architecture Note');
        return note ? { title: note.title, hasTag: (note.tags || []).includes('e2e-tag') } : null;
      })
      .toEqual({ title: 'E2E Architecture Note', hasTag: true });
  });

  test('E2E-03: Block Editor — Find & Replace, Comments Drawer, Version History & Focus Mode', async () => {
    // 1. Find & Replace (Cmd/Ctrl+F)
    await page.keyboard.press(`${MOD}+f`);
    const findInput = page.locator('input[placeholder="Find in note…"]');
    await expect(findInput).toBeVisible();
    await findInput.fill('alpha');
    await expect(page.getByText('1 / 2')).toBeVisible();

    // Expand Replace & Replace All
    await page.getByRole('button', { name: 'Replace', exact: true }).click();
    await page.locator('input[placeholder="Replace with…"]').fill('omega');
    await auditor.auditFrame(page, 'editor-find-replace', { clipSelector: '[data-testid="find-replace-bar"]' });
    await page.getByRole('button', { name: 'Replace all', exact: true }).click();
    await expect(page.locator('.mote-prose')).toContainText('omega beta omega');
    await findInput.press('Escape');
    await expect(findInput).toBeHidden();

    // 2. Comments Drawer
    await page.locator('button[title="Comments (⌘⇧M)"]').click();
    await expect(page.getByText('Comments', { exact: true })).toBeVisible();
    const commentBox = page.locator('textarea[placeholder*="Add a page comment"]');
    await commentBox.fill('E2E comment verified');
    await commentBox.press(`${MOD}+Enter`);
    await expect(page.getByText('E2E comment verified')).toBeVisible();
    await auditor.auditFrame(page, 'editor-comments-drawer');
    // Close comments drawer cleanly with Escape
    await page.keyboard.press('Escape');
    await expect(commentBox).toBeHidden();

    // 3. Version History via calm Document ⋯ Menu
    await page.getByRole('button', { name: 'Document actions' }).click();
    await expect(page.getByRole('button', { name: /Version history/i })).toBeVisible();
    await auditor.auditFrame(page, 'editor-document-menu');
    await page.getByRole('button', { name: /Version history/i }).click();
    await expect(page.locator('aside').getByText('Version history', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByText('Manual').first()).toBeVisible();
    await auditor.auditFrame(page, 'editor-history-drawer');
    await page.keyboard.press('Escape');
    await expect(page.getByText('Version history')).toBeHidden();

    // 4. Focus Mode (Cmd/Ctrl+.)
    await page.keyboard.press(`${MOD}+.`);
    await expect(page.getByRole('button', { name: /Exit focus/i })).toBeVisible();
    await auditor.auditFrame(page, 'editor-focus-mode');
    await page.keyboard.press(`${MOD}+.`);
    await expect(page.getByRole('button', { name: /Exit focus/i })).toBeHidden();
  });

  test('E2E-04: Collections — Create, Saved Views, Inline Records & Side-Peek Drawer', async () => {
    const beforeWs = (await (await fetch(`${apiBaseUrl}/api/v1/workspace`, { headers: apiHeaders() })).json()) as {
      databases: Array<{ id: string }>;
      notes: Array<{ database_id?: string | null }>;
    };
    const beforeCols = beforeWs.databases.length;
    const beforeRecs = beforeWs.notes.filter((n) => Boolean(n.database_id)).length;

    // Open Command Palette and create a new Collection
    await page.keyboard.press(`${MOD}+k`);
    const paletteInput = page.locator('input[placeholder*="Search notes"]');
    await expect(paletteInput).toBeVisible();
    await paletteInput.fill('>New Collection');
    await paletteInput.press('Enter');

    // Collection view should load with Table & Split "+ New" button
    const newRecordBtn = page.locator('button[title="New record"]');
    await expect(newRecordBtn).toBeVisible();

    // Create a record -> automatically opens Record Side-Peek Drawer for immediate editing
    await newRecordBtn.click();
    await expect
      .poll(async () => {
        const res = await fetch(`${apiBaseUrl}/api/v1/workspace`, { headers: apiHeaders() });
        const ws = (await res.json()) as { databases: Array<{ id: string }>; notes: Array<{ database_id?: string | null }> };
        return {
          cols: ws.databases.length,
          records: ws.notes.filter((n) => Boolean(n.database_id)).length,
        };
      })
      .toEqual({ cols: beforeCols + 1, records: beforeRecs + 1 });

    // Verify Side-Peek Drawer opened with record title input & closes cleanly on Escape
    const closePeekBtn = page.getByRole('button', { name: 'Close side peek' });
    await expect(closePeekBtn).toBeVisible();
    await expect(page.locator('textarea[placeholder="Untitled"], input[placeholder="Untitled"]').first()).toBeVisible();
    await auditor.auditFrame(page, 'collection-side-peek');
    await page.keyboard.press('Escape');
    await expect(closePeekBtn).toBeHidden();

    // Create a saved Board view via "+ View" popover
    await page.locator('button[title="Add saved view"]').click();
    await expect(page.getByText('New Saved View')).toBeVisible();
    await auditor.auditFrame(page, 'collection-add-view-popover');
    await page.getByRole('button', { name: /Board/i }).first().click();
    await page.getByRole('button', { name: /Create View/i }).click();

    // Verify new Board view persisted in workspace views
    await expect
      .poll(async () => {
        const res = await fetch(`${apiBaseUrl}/api/v1/workspace`, { headers: apiHeaders() });
        const ws = (await res.json()) as { views: Array<{ view_type: string }> };
        return ws.views.some((v) => v.view_type === 'board');
      })
      .toBe(true);
    await auditor.auditFrame(page, 'collection-board-view');

    // Switch back to Table view cleanly
    await page.getByRole('button', { name: /Table/i }).first().click();
  });

  test('E2E-05: Infinite Canvas — Draw Shape, Selection Mini-Bar, Duplicate & Import Mermaid', async () => {
    // Create a new Canvas via Command Palette
    await page.keyboard.press(`${MOD}+k`);
    const paletteInput = page.locator('input[placeholder*="Search notes"]');
    await paletteInput.fill('>New Canvas');
    await paletteInput.press('Enter');

    const titleInput = page.locator('input[placeholder="Untitled Canvas"]');
    await expect(titleInput).toBeVisible();

    // Select Rectangle tool ('r') and drag on SVG canvas
    const svg = page.locator('svg[data-mote-canvas="true"], main svg').first();
    await expect(svg).toBeVisible();
    await page.keyboard.press('r');
    const box = await svg.boundingBox();
    expect(box).not.toBeNull();
    if (box) {
      await page.mouse.move(box.x + 220, box.y + 180);
      await page.mouse.down();
      await page.mouse.move(box.x + 360, box.y + 270, { steps: 6 });
      await page.mouse.up();
    }

    // Duplicate selected shape (Cmd/Ctrl+D)
    await page.keyboard.press(`${MOD}+d`);

    // Import Mermaid diagram into canvas via topbar ⋯ menu
    await page.getByRole('button', { name: 'Canvas options' }).click();
    await page.getByRole('button', { name: /Import Mermaid/i }).click();
    await expect(page.getByText('Import Mermaid Diagram')).toBeVisible();
    await page.locator('textarea').last().fill('flowchart LR\n  A[Idea] --> B[Ship]');
    await auditor.auditFrame(page, 'canvas-import-mermaid-modal', { clipSelector: '.mote-glass-sheet' });
    await page.getByRole('button', { name: /Merge into Canvas|Replace Canvas/i }).click();

    // Verify rendered Mermaid labels, dark-mode stroke/fill adaptation & persisted elements in Go sidecar
    await expect(page.getByText('Idea').first()).toBeVisible();
    await expect(page.getByText('Ship').first()).toBeVisible();
    await auditor.auditFrame(page, 'canvas-diagram-rendered');

    // Verify reactive Dark Mode adaptation on live Canvas SVG (Mermaid paper fill + ink connector stroke)
    await page.evaluate(() => {
      document.documentElement.classList.add('dark');
    });
    const canvasSvg = page.locator('svg[data-mote-canvas="true"]').first();
    await expect(canvasSvg).toHaveAttribute('data-theme', 'dark');
    const darkCanvasCheck = await canvasSvg.evaluate((el) => {
      const fills = Array.from(el.querySelectorAll('rect'))
        .map((r) => (r.getAttribute('fill') || '').toLowerCase())
        .filter((f) => f && !f.startsWith('url('));
      const strokes = Array.from(el.querySelectorAll('path, line, rect'))
        .map((p) => (p.getAttribute('stroke') || '').toLowerCase())
        .filter(Boolean);
      const texts = Array.from(el.querySelectorAll('text'))
        .map((t) => (t.getAttribute('fill') || '').toLowerCase())
        .filter(Boolean);
      return { fills, strokes, texts };
    });
    expect(darkCanvasCheck.fills).toContain('#23262e');
    expect(darkCanvasCheck.fills).not.toContain('#ffffff');
    expect(darkCanvasCheck.strokes).toContain('#e5e7eb');
    expect(darkCanvasCheck.strokes).not.toContain('#0a0a0a');
    expect(darkCanvasCheck.texts).toContain('#f1f5f9');
    await page.evaluate(() => {
      document.documentElement.classList.remove('dark');
    });
    await expect(canvasSvg).toHaveAttribute('data-theme', 'light');

    await page.keyboard.press(`${MOD}+s`);
    let savedBoardId = '';
    await expect
      .poll(async () => {
        const res = await fetch(`${apiBaseUrl}/api/v1/workspace`, { headers: apiHeaders() });
        const ws = (await res.json()) as { whiteboards: Array<{ id: string; title: string; is_embedded?: boolean }> };
        const wb = ws.whiteboards.find((w) => !w.is_embedded && w.title === 'Untitled Canvas') ?? ws.whiteboards[0];
        if (!wb) return 0;
        savedBoardId = wb.id;
        const det = (await (await fetch(`${apiBaseUrl}/api/v1/whiteboards/${wb.id}`, { headers: apiHeaders() })).json()) as {
          scene_json?: { elements?: unknown[] };
        };
        return det.scene_json?.elements?.length ?? 0;
      })
      .toBeGreaterThanOrEqual(3);

    // Verify Go sidecar dark SVG export matches adaptive dark theme (no dark ink or white paper leak)
    expect(savedBoardId).not.toBe('');
    const darkSvgRes = await fetch(`${apiBaseUrl}/api/v1/whiteboards/${savedBoardId}/svg?dark=1`, { headers: apiHeaders() });
    expect(darkSvgRes.ok).toBe(true);
    const darkSvgText = await darkSvgRes.text();
    expect(darkSvgText).toContain('#19191b');
    expect(darkSvgText).toContain('#f4f4f5');
    expect(darkSvgText).not.toContain('stroke="#1f2329"');
    expect(darkSvgText).not.toContain('fill="#ffffff"');
  });

  test('E2E-06: Sidebar Tree, Folders, Knowledge Graph & Split View', async () => {
    // Toggle docked Sidebar (Cmd/Ctrl+\)
    await page.keyboard.press(`${MOD}+\\`);
    await expect(page.locator('aside').first()).toBeVisible();

    // Create a Folder via Command Palette (1-step inline folder naming)
    await page.keyboard.press(`${MOD}+k`);
    const paletteInput = page.locator('input[placeholder*="Search notes"]');
    await paletteInput.fill('>New Folder');
    await paletteInput.press('Enter');
    const folderDraftInput = page.locator('input[placeholder="Folder name…"]');
    await expect(folderDraftInput).toBeVisible();
    await folderDraftInput.fill('New Folder');
    await folderDraftInput.press('Enter');
    await expect(page.getByText('New Folder').first()).toBeVisible();

    // Open Knowledge Graph: simplified single search bar, zero Global/Local/Type/Folder/Tag filter clutter
    await page.keyboard.press(`${MOD}+k`);
    await paletteInput.fill('>Open Graph');
    await paletteInput.press('Enter');
    await expect(page.getByText('Graph', { exact: true }).first()).toBeVisible();
    await expect(page.locator('input[aria-label="Search graph nodes"]')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Global', exact: true })).toHaveCount(0);

    // Verify redesigned Workspace Switcher popover in Sidebar footer always shows current workspace
    await page.getByTestId('sidebar-workspace-switcher').click();
    const wsPop = page.getByTestId('workspace-switcher-popover');
    await expect(wsPop).toBeVisible();
    await expect(wsPop.getByText('Workspaces')).toBeVisible();
    await expect(wsPop.getByText('Open or Create Workspace…')).toBeVisible();
    await auditor.auditFrame(page, 'sidebar-workspace-switcher');
    await page.keyboard.press('Escape');
    await expect(wsPop).toBeHidden();

    // Navigate to our E2E note via Command Palette (scoped inside cmdk listbox) and open Split View
    await page.keyboard.press(`${MOD}+k`);
    await paletteInput.fill('E2E Architecture Note');
    const paletteHit = page.locator('div.fixed.inset-0').getByRole('option', { name: /E2E Architecture Note/i }).first();
    await expect(paletteHit).toBeVisible();
    await paletteHit.click();
    await expect(page.locator('textarea[placeholder="Untitled"], input[placeholder="Untitled"]').first()).toHaveValue('E2E Architecture Note');

    // Regression: Note -> Graph while docked sidebar is open must show global Back button for 1-click return
    await expect(page.locator('aside').first()).toBeVisible();
    await page.keyboard.press(`${MOD}+k`);
    await paletteInput.fill('>Open Graph');
    await paletteInput.press('Enter');
    await expect(page.locator('input[aria-label="Search graph nodes"]')).toBeVisible();
    await expect(page.locator('aside').first()).toBeVisible();
    const globalBackBtn = page.getByRole('button', { name: 'Back', exact: true });
    await expect(globalBackBtn).toBeVisible();
    // Verify GraphView canvas reacts immediately when theme toggles to Dark Mode
    const graphCanvas = page.locator('canvas[data-mote-graph="true"]').first();
    await expect(graphCanvas).toHaveAttribute('data-theme', 'light');
    await page.evaluate(() => {
      document.documentElement.classList.add('dark');
    });
    await expect(graphCanvas).toHaveAttribute('data-theme', 'dark');
    await page.evaluate(() => {
      document.documentElement.classList.remove('dark');
    });
    await expect(graphCanvas).toHaveAttribute('data-theme', 'light');
    await auditor.auditFrame(page, 'graph-with-docked-sidebar-and-back');
    await globalBackBtn.click();
    await expect(page.locator('textarea[placeholder="Untitled"], input[placeholder="Untitled"]').first()).toHaveValue('E2E Architecture Note');

    await page.keyboard.press(`${MOD}+Alt+\\`);
    await expect(page.locator('button[title="Swap left and right panes"]')).toBeVisible();
    // Verify inline Mermaid code block inside Welcome to Mote re-renders cleanly in Dark Mode
    const splitMermaid = page.locator('[data-mote-mermaid-theme]').first();
    await expect(splitMermaid).toBeVisible();
    await expect(splitMermaid).toHaveAttribute('data-mote-mermaid-theme', 'light');
    await page.evaluate(() => {
      document.documentElement.classList.add('dark');
    });
    await expect(splitMermaid).toHaveAttribute('data-mote-mermaid-theme', 'dark');
    await page.evaluate(() => {
      document.documentElement.classList.remove('dark');
    });
    await expect(splitMermaid).toHaveAttribute('data-mote-mermaid-theme', 'light');
    await auditor.auditFrame(page, 'editor-split-view');
    await page.locator('button[title="Close split view"]').click();
    await expect(page.locator('button[title="Swap left and right panes"]')).toBeHidden();

    // Regression: hovering the collapsed sidebar toggle must float the sidebar with position:fixed (0px layout shift, zero flicker)
    await page.keyboard.press(`${MOD}+\\`);
    const sidebarToggle = page.locator('button[title^="Sidebar ("]');
    await expect(sidebarToggle).toBeVisible();
    const beforeBox = await sidebarToggle.boundingBox();
    expect(beforeBox).not.toBeNull();
    await sidebarToggle.hover();
    const floatingAside = page.locator('aside.mote-glass-sidebar-floating');
    await expect(floatingAside).toBeVisible();
    const computedPos = await floatingAside.evaluate((el) => getComputedStyle(el).position);
    expect(computedPos).toBe('fixed');
    await page.waitForTimeout(380); // longer than 220ms hover-close timer -> must stay open without oscillating
    await expect(floatingAside).toBeVisible();
    const afterBox = await sidebarToggle.boundingBox();
    expect(afterBox).not.toBeNull();
    expect(Math.abs((afterBox?.x ?? 0) - (beforeBox?.x ?? 0))).toBeLessThanOrEqual(1);
    // Click toggle to re-dock sidebar cleanly
    await sidebarToggle.click();
    await expect(floatingAside).toBeHidden();
  });

  test('E2E-07: Hidden Space Privacy Isolation & Unhide', async () => {
    // Create a private note via Go sidecar API and verify foreground hides it while Hidden Space displays it
    const created = await page.evaluate(
      async ({ base, token }) => {
        const r = await fetch(`${base}/api/v1/notes`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', 'X-Mote-Token': token },
          body: JSON.stringify({ title: 'Secret E2E Note', markdown: 'Top secret body', hidden: true }),
        });
        return await r.json();
      },
      { base: apiBaseUrl, token: apiToken },
    );
    expect(created.id).toBeTruthy();

    // Go to Workspace Home: Secret E2E Note MUST NOT appear in foreground Home
    await page.getByRole('button', { name: 'Workspace', exact: true }).first().click();
    await page.waitForTimeout(300);
    await expect(page.getByText('Secret E2E Note')).toHaveCount(0);

    // Open Hidden Space (Cmd/Ctrl+Shift+H)
    await page.keyboard.press(`${MOD}+Shift+h`);
    await expect(page.getByRole('heading', { name: 'Hidden' })).toBeVisible();
    await expect(page.getByText('Secret E2E Note')).toBeVisible();
    await auditor.auditFrame(page, 'hidden-space');

    // Unhide the note and verify it moves out of Hidden Space and appears in Sidebar Workspace tree
    await page.getByRole('button', { name: /Unhide/i }).first().click();
    await expect(page.locator('main').getByText('Secret E2E Note')).toHaveCount(0);
    await expect(page.locator('aside').getByText('Secret E2E Note')).toBeVisible();
  });

  test('E2E-08: Settings — 1:1 Appearance, Progressive E2EE Sync, Shortcuts & Updates UI', async () => {
    await page.keyboard.press(`${MOD}+,`);
    await expect(page.getByRole('heading', { name: 'Settings' })).toBeVisible();

    // Appearance tab: unified single Liquid Glass style (3 sections: Theme, Page width, Text size; NO Reduce transparency or Offline spellcheck)
    await expect(page.getByText('Theme', { exact: true })).toBeVisible();
    await expect(page.getByText('Page width', { exact: true })).toBeVisible();
    await expect(page.getByText('Text size', { exact: true })).toBeVisible();
    await expect(page.getByText('Reduce transparency', { exact: true })).toHaveCount(0);
    await expect(page.getByText(/Offline spellcheck/i)).toHaveCount(0);

    // Measure zero-layout-shift baseline on Appearance tab (Principle 4)
    const settingsH1 = page.getByRole('heading', { name: 'Settings' });
    const appearH1Box = await settingsH1.boundingBox();
    expect(appearH1Box).not.toBeNull();
    await auditor.auditFrame(page, 'settings-appearance');

    // Sync & Data tab (1:1 progressive Sync folder + Workspaces + Data & backup + Hidden Space + Updates + Developer tools)
    await page.getByRole('button', { name: /Sync & Data/i }).click();
    await expect(page.getByText('Sync folder', { exact: true })).toBeVisible();
    await expect(page.getByText('Workspaces', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: /Choose…|Change…/i })).toBeVisible();
    await expect(page.getByText('Import files…')).toBeVisible();
    await expect(page.getByText('Import folder…')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Export .zip…' })).toBeVisible();
    await expect(page.getByText('Hidden Space', { exact: true })).toBeVisible();
    await expect(page.getByText('Updates', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: /Check for updates/i })).toBeVisible();
    await expect(page.getByRole('button', { name: /Replay welcome setup/i })).toBeVisible();
    const syncH1Box = await settingsH1.boundingBox();
    expect(Math.abs((syncH1Box?.x ?? 0) - (appearH1Box?.x ?? 0))).toBeLessThanOrEqual(0.5);
    await auditor.auditFrame(page, 'settings-sync-data');

    // Shortcuts tab: zero horizontal jump + ALL global & in-app shortcuts editable with × clear & Reset
    await page.getByRole('button', { name: /Shortcuts/i }).click();
    await expect(page.getByText('Global & Navigation')).toBeVisible();
    await expect(page.getByText('Global Quick Note')).toBeVisible();
    await expect(page.getByText('Global Quick Note Hotkey')).toHaveCount(0);
    const shortcutsH1Box = await settingsH1.boundingBox();
    expect(Math.abs((shortcutsH1Box?.x ?? 0) - (appearH1Box?.x ?? 0))).toBeLessThanOrEqual(0.5);
    await auditor.auditFrame(page, 'settings-shortcuts');

    // Verify in-app shortcut (New Note) can be cleared & reset cleanly
    await expect(page.getByTestId('shortcut-input-new_note')).toBeVisible();
    await page.getByTestId('shortcut-clear-new_note').click();
    await expect(page.getByTestId('shortcut-input-new_note')).toContainText('Click to set…');
    await page.getByRole('button', { name: 'Reset all to defaults' }).click();
    await expect(page.getByTestId('shortcut-clear-new_note')).toBeVisible();

    const clearBtn = page.getByTestId('quicknote-hotkey-clear');
    if ((await clearBtn.count()) > 0) {
      await clearBtn.click();
      await expect(page.getByTestId('quicknote-hotkey-input')).toContainText('Click to set…');
      await page.getByRole('button', { name: 'Reset', exact: true }).first().click();
    }
  });

  test('E2E-09: Real Secondary Window — Quick Note Floating Capture (Save & New + Tag Chips)', async () => {
    const winPromise = app.waitForEvent('window');
    await page.evaluate(async () => {
      await (window as unknown as { moteDesktop: { openQuickNote: () => Promise<void> } }).moteDesktop.openQuickNote();
    });
    const qnWin = await winPromise;
    await qnWin.waitForLoadState('domcontentloaded');

    // Quick Note should default destination to "Inbox"
    await expect(qnWin.getByRole('button', { name: /Inbox/i })).toBeVisible();

    await qnWin.getByTestId('quicknote-title-toggle').click();
    const titleField = qnWin.getByTestId('quicknote-title-input');
    await expect(titleField).toBeVisible();
    await titleField.fill('Quick E2E Capture');
    const qnComposer = qnWin.getByTestId('quicknote-composer');
    await qnComposer.click();
    await qnWin.keyboard.type('Captured directly from Electron floating window');
    await qnWin.getByRole('button', { name: 'Tag', exact: true }).click();
    const tagBox = qnWin.locator('input[placeholder="Tag name…"]');
    await tagBox.fill('quickcap');
    await tagBox.press('Enter');
    await expect(qnWin.getByText('#quickcap')).toBeVisible();
    await auditor.auditFrame(qnWin, 'window-quick-note');

    // Click Save & New -> note persists in Go SQLite inside Inbox and form clears cleanly
    await qnWin.getByRole('button', { name: /Save & New/i }).click();
    await expect(titleField).toBeHidden();

    await expect
      .poll(async () => {
        const res = await fetch(`${apiBaseUrl}/api/v1/workspace`, { headers: apiHeaders() });
        const ws = (await res.json()) as {
          notes: Array<{ title: string; folder_id: string | null; inbox_state?: string; tags: string[] }>;
        };
        const hit = ws.notes.find((n) => n.title === 'Quick E2E Capture');
        return hit
          ? {
              inInbox: hit.folder_id === '00000000-0000-7000-8000-000000000010',
              active: hit.inbox_state === 'active',
              hasTag: (hit.tags || []).includes('quickcap'),
            }
          : null;
      })
      .toEqual({ inInbox: true, active: true, hasTag: true });

    // Close Quick Note window via Escape
    await qnWin.keyboard.press('Escape');
  });

  test('E2E-10: Real Secondary Window — External .md Editor (YAML Frontmatter + Rich Blocks + Disk Save)', async () => {
    const extPath = path.join(tmpRoot, 'external-e2e.md');
    const initialYaml = '---\ntitle: External E2E\ntags:\n  - yaml\n---\n';
    fs.writeFileSync(extPath, `${initialYaml}\n# Hello Disk\n\nOriginal paragraph.\n`, 'utf8');

    const winPromise = app.waitForEvent('window');
    await page.evaluate(async (p) => {
      await (window as unknown as { moteDesktop: { openExternalMarkdown: (fp: string) => Promise<string | null> } }).moteDesktop.openExternalMarkdown(p);
    }, extPath);
    const mdWin = await winPromise;
    await mdWin.waitForLoadState('domcontentloaded');

    await expect(mdWin.getByText('external-e2e.md')).toBeVisible();
    await expect(mdWin.getByText('YAML', { exact: true })).toBeVisible();
    const prose = mdWin.locator('.mote-prose');
    await expect(prose).toContainText('Hello Disk');
    await expect(prose).toContainText('Original paragraph.');

    // Append text & save back to disk
    await prose.click();
    await mdWin.keyboard.press('End');
    await mdWin.keyboard.type(' Edited in Mote.');
    await mdWin.getByRole('button', { name: /^Save$/i }).click();
    await expect(mdWin.getByText('Saved to disk')).toBeVisible();
    await auditor.auditFrame(mdWin, 'window-external-md');

    // Verify disk file preserved exact YAML frontmatter AND saved edit
    const savedRaw = fs.readFileSync(extPath, 'utf8');
    expect(savedRaw.startsWith(initialYaml)).toBe(true);
    expect(savedRaw).toContain('Edited in Mote.');

    await mdWin.close();
  });

  test('E2E-11: Inbox Memos Stream, Inline Capture, Policy Popover & Move Out Exemption', async () => {
    // Ensure sidebar is visible and open Inbox
    if ((await page.getByTestId('sidebar-inbox').count()) === 0) {
      await page.keyboard.press(`${MOD}+\\`);
    }
    await page.getByTestId('sidebar-inbox').click();
    await expect(page.getByRole('heading', { name: 'Inbox' })).toBeVisible();

    // Quick Note capture from E2E-09 should already be visible in Inbox Active stream!
    await expect(page.getByText('Quick E2E Capture')).toBeVisible();

    // Inline Memos capture with optional collapsible document title + rich editor todo checkbox + inline title editing
    await page.getByTestId('inbox-title-toggle').click();
    await page.getByTestId('inbox-title-input').fill('Initial Memo Title');
    const composer = page.getByTestId('inbox-composer');
    await composer.click();
    await page.keyboard.type('Inline memo thought from E2E #memos');
    await page.keyboard.press('Enter');
    await page.keyboard.type('- [ ] Check off directly in Inbox');
    await page.getByTestId('inbox-capture-btn').click();
    await expect(page.getByText('Initial Memo Title')).toBeVisible();
    await expect(page.getByText('Inline memo thought from E2E')).toBeVisible();

    // Inline edit title & body directly inside Inbox card
    const memoCard = page.getByTestId('inbox-card').filter({ hasText: 'Initial Memo Title' }).first();
    await memoCard.hover();
    await memoCard.getByRole('button', { name: 'Edit memo' }).click();
    await page.getByTestId('inbox-inline-title').fill('Edited Inbox Title');
    await page.getByTestId('inbox-inline-save').click();
    await expect(page.getByText('Edited Inbox Title')).toBeVisible();

    const inboxTodo = page.locator('input.mote-checkbox[aria-label="Check off directly in Inbox"]');
    await expect(inboxTodo).toBeVisible();
    await inboxTodo.click();
    await expect(inboxTodo).toBeChecked();

    // Open Policy popover, inspect 3-step diagram, verify no Off / disable options exist, and switch Stage 1 to 14d
    await page.getByTestId('inbox-policy-trigger').click();
    const pop = page.getByTestId('inbox-policy-popover');
    await expect(pop).toBeVisible();
    await expect(pop.getByText('Active', { exact: true })).toBeVisible();
    await expect(pop.getByText('Stale', { exact: true })).toBeVisible();
    await expect(pop.getByText('Trash', { exact: true })).toBeVisible();
    await expect(pop.getByRole('button', { name: 'Off', exact: true })).toHaveCount(0);
    await expect(pop.getByRole('switch', { name: 'Enable Inbox auto-lifecycle' })).toHaveCount(0);
    await pop.getByRole('button', { name: '14d', exact: true }).first().click();
    await auditor.auditFrame(page, 'inbox-stream-and-policy');

    await expect
      .poll(async () => {
        const r = await fetch(`${apiBaseUrl}/api/v1/inbox/policy`, { headers: apiHeaders() });
        const pol = (await r.json()) as { stale_after_days: number };
        return pol.stale_after_days;
      })
      .toBe(14);

    // Backend HTTP API also rejects turning off any auto-transition stage or disabling lifecycle
    for (const badBody of [{ enabled: false }, { stale_after_days: 0 }, { auto_delete_after_days: 0 }]) {
      const badRes = await fetch(`${apiBaseUrl}/api/v1/inbox/policy`, {
        method: 'PATCH',
        headers: { ...apiHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify(badBody),
      });
      expect(badRes.status).toBe(400);
    }
    await page.keyboard.press('Escape');

    // Graduate "Quick E2E Capture" out of Inbox -> Workspace Root (clears inbox_state)
    const firstCard = page.getByTestId('inbox-card').filter({ hasText: 'Quick E2E Capture' }).first();
    await firstCard.hover();
    await firstCard.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Workspace Root' })).toBeVisible();
    await auditor.auditFrame(page, 'inbox-move-triage-modal');
    await page.getByRole('button', { name: 'Workspace Root' }).click();

    await expect
      .poll(async () => {
        const res = await fetch(`${apiBaseUrl}/api/v1/workspace`, { headers: apiHeaders() });
        const ws = (await res.json()) as { notes: Array<{ title: string; folder_id: string | null; inbox_state?: string }> };
        const n = ws.notes.find((x) => x.title === 'Quick E2E Capture');
        return n ? { folder: n.folder_id, state: n.inbox_state || '' } : null;
      })
      .toEqual({ folder: null, state: '' });
  });

  test('E2E-12: Skills Hub — 4 Built-in Skills, Create Custom Skill & Safe Sync to Disk', async () => {
    await page.getByTestId('sidebar-skills').click();
    await expect(page.getByRole('heading', { name: 'Skills' })).toBeVisible();

    // All 4 canonical built-in skills present
    await expect(page.getByTestId('skill-card-mote')).toBeVisible();
    await expect(page.getByTestId('skill-card-mote-inbox-organizer')).toBeVisible();
    await expect(page.getByTestId('skill-card-mote-workspace-lint')).toBeVisible();
    await expect(page.getByTestId('skill-card-mote-agent-memory')).toBeVisible();

    // Open multi-file built-in `mote` bundle -> verify breadcrumb file switcher + non-empty bundle folder navigation
    await page.getByTestId('skill-card-mote').click();
    await expect(page.locator('.mote-prose')).toBeVisible();
    await expect(page.getByTestId('skill-bundle-switcher')).toBeVisible();
    await page.getByTestId('skill-bundle-switcher').click();
    const bundleMenu = page.getByTestId('skill-bundle-menu');
    await expect(bundleMenu).toBeVisible();
    await expect(bundleMenu.getByText('SKILL.md', { exact: true })).toBeVisible();
    await expect(bundleMenu.getByText('references/commands.md', { exact: true })).toBeVisible();
    await bundleMenu.getByText('references/commands.md', { exact: true }).click();
    await expect(page.locator('header').getByText('commands.md', { exact: true })).toBeVisible();

    // Open bundle folder from switcher -> must show SKILL.md & references (never an empty dead-end folder!)
    await page.getByTestId('skill-bundle-switcher').click();
    await page.getByTestId('skill-bundle-open-folder').click();
    await expect(page.locator('main').getByText('SKILL.md').first()).toBeVisible();
    await expect(page.locator('main').getByText('references').first()).toBeVisible();
    // Clicking Skills in HomeView's breadcrumb must return straight to Skills Hub
    await page.locator('header').getByRole('button', { name: 'Skills', exact: true }).click();
    await expect(page.getByTestId('skill-card-mote')).toBeVisible();

    // Create a custom skill -> opens in NoteEditor -> return via Skills breadcrumb
    await page.getByTestId('skills-new-btn').click();
    await page.getByTestId('skill-slug-input').fill('e2e-custom-skill');
    await page.getByTestId('skill-desc-input').fill('Skill created in Playwright E2E');
    await auditor.auditFrame(page, 'skills-create-modal');
    await page.getByTestId('skill-create-submit').click();
    await expect(page.locator('.mote-prose')).toBeVisible();
    // Skill editor topbar exposes direct Sync pill without returning to Skills Hub
    await expect(page.getByTestId('editor-skill-sync-btn')).toBeVisible();

    // Return to Skills Hub via breadcrumb or sidebar
    await page.getByTestId('sidebar-skills').click();
    await expect(page.getByTestId('skill-card-e2e-custom-skill')).toBeVisible();

    // Sync to hermetic temp directory via UI Sync popover
    const syncOutDir = path.join(tmpRoot, 'synced-skills');
    fs.mkdirSync(syncOutDir, { recursive: true });
    await page.getByTestId('skills-sync-trigger').click();
    const syncPop = page.getByTestId('skills-sync-popover');
    await expect(syncPop).toBeVisible();
    await expect(syncPop.getByText(/This device only/i)).toBeVisible();
    await expect(syncPop.getByText(/Auto-sync on edit/i)).toBeVisible();
    // Verify Tahoe unified checkbox inside popover
    await expect(syncPop.locator('input.mote-checkbox')).toHaveCount(1);
    await auditor.auditFrame(page, 'skills-hub-sync-popover');
    await syncPop.locator('input[placeholder="Optional custom folder path…"]').fill(syncOutDir);
    await page.getByTestId('skills-sync-now-btn').click();

    await expect
      .poll(() => fs.existsSync(path.join(syncOutDir, 'e2e-custom-skill', 'SKILL.md')))
      .toBe(true);
    expect(fs.existsSync(path.join(syncOutDir, 'e2e-custom-skill', '.mote-skill.json'))).toBe(true);
    expect(fs.existsSync(path.join(syncOutDir, 'mote-inbox-organizer', 'SKILL.md'))).toBe(true);
    await page.keyboard.press('Escape');
  });

  test('E2E-13: Lean System Memory Collection, Side-Peek Tahoe Checkbox & Cross-Agent Recall', async () => {
    // Add a pinned memory via API so we verify lean 5-prop schema, Side-Peek Tahoe Checkbox, and recall
    const remRes = await fetch(`${apiBaseUrl}/api/v1/memory`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...apiHeaders() },
      body: JSON.stringify({
        title: 'Never use sparkles icon in Mote UI',
        content: 'Enforced across all desktop components.',
        kind: 'rule',
        project: 'Mote',
        source_agent: 'claude',
        pinned: true,
      }),
    });
    expect(remRes.status).toBe(201);

    await page.getByTestId('sidebar-memory').click();
    await expect(page.getByRole('heading', { name: 'Memory' })).toBeVisible();
    await expect(page.getByText('Never use sparkles icon in Mote UI').first()).toBeVisible();
    // Default Memory "All" view must have ZERO cluttered system-field filter/sort chips and ZERO Sync Agents chrome
    await expect(page.getByText(/__sys_edited|Status is not/i)).toHaveCount(0);
    await expect(page.getByTestId('memory-sync-trigger')).toHaveCount(0);

    // Open Side-Peek for the memory record and verify lean schema (zero hidden bloat properties) & Tahoe Checkbox
    await page.getByText('Never use sparkles icon in Mote UI').first().click();
    await expect(page.locator('input.mote-checkbox').first()).toBeVisible();
    await expect(page.getByText(/Show \d+ hidden propert/i)).toHaveCount(0);
    // Verify ZERO unstyled raw checkboxes exist anywhere in the DOM
    const unstyledCheckboxes = await page.locator('input[type="checkbox"]:not(.mote-checkbox)').count();
    expect(unstyledCheckboxes).toBe(0);
    await auditor.auditFrame(page, 'memory-collection-side-peek');
    await page.keyboard.press('Escape');

    // Verify cross-agent recall directly against Mote's single Memory source of truth
    const recallRes = await fetch(`${apiBaseUrl}/api/v1/memory/recall`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...apiHeaders() },
      body: JSON.stringify({ query: 'sparkles icon UI', project: 'Mote', limit: 5 }),
    });
    expect(recallRes.status).toBe(200);
    const recalled = (await recallRes.json()) as { items: Array<{ title: string }> };
    expect(recalled.items[0]?.title).toBe('Never use sparkles icon in Mote UI');
  });

  test('E2E-14: Workspace Lint Modal via Command Palette & Live Streamlined 16-Tool MCP Verification', async () => {
    // Trigger Lint Workspace via Cmd/Ctrl+K Command Palette
    await page.keyboard.press(`${MOD}+k`);
    const cmdInput = page.locator('input[placeholder*="Search notes"]');
    await expect(cmdInput).toBeVisible();
    await cmdInput.fill('Lint Workspace');
    await page.getByText('Lint Workspace', { exact: true }).first().click();
    await expect(page.getByTestId('lint-modal')).toBeVisible();
    await expect(page.getByText(/notes · \d+ms/)).toBeVisible();
    await auditor.auditFrame(page, 'workspace-lint-modal');
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('lint-modal')).toBeHidden();

    // Verify live HTTP MCP endpoint exposes the streamlined 16-tool surface and executes get_workspace_overview + get_context_pack
    const mcpInit = await fetch(`${apiBaseUrl}/mcp`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
        ...apiHeaders(),
      },
      body: JSON.stringify({
        jsonrpc: '2.0',
        id: 1,
        method: 'initialize',
        params: {
          protocolVersion: '2025-06-18',
          capabilities: {},
          clientInfo: { name: 'e2e-verifier', version: '1.0' },
        },
      }),
    });
    expect(mcpInit.status).toBe(200);
    const sid = mcpInit.headers.get('Mcp-Session-Id') || '';

    const mcpTools = await fetch(`${apiBaseUrl}/mcp`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
        ...(sid ? { 'Mcp-Session-Id': sid } : {}),
        ...apiHeaders(),
      },
      body: JSON.stringify({ jsonrpc: '2.0', id: 2, method: 'tools/list' }),
    });
    expect(mcpTools.status).toBe(200);
    const toolsJson = (await mcpTools.json()) as { result: { tools: Array<{ name: string }> } };
    expect(toolsJson.result.tools.length).toBe(16);
    expect(toolsJson.result.tools.map((t) => t.name)).toContain('get_context_pack');

    const mcpStatus = await fetch(`${apiBaseUrl}/mcp`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
        ...(sid ? { 'Mcp-Session-Id': sid } : {}),
        ...apiHeaders(),
      },
      body: JSON.stringify({
        jsonrpc: '2.0',
        id: 3,
        method: 'tools/call',
        params: { name: 'get_workspace_overview', arguments: { action: 'status' } },
      }),
    });
    expect(mcpStatus.status).toBe(200);
    const stJson = (await mcpStatus.json()) as {
      result: { isError?: boolean; structuredContent: { skills_count: number; memories_active: number } };
    };
    expect(stJson.result.isError).toBeFalsy();
    expect(stJson.result.structuredContent.skills_count).toBeGreaterThanOrEqual(5);
    expect(stJson.result.structuredContent.memories_active).toBeGreaterThanOrEqual(1);

    // Verify get_context_pack assembles memories + notes + skills in a single budgeted call
    const mcpPack = await fetch(`${apiBaseUrl}/mcp`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
        ...(sid ? { 'Mcp-Session-Id': sid } : {}),
        ...apiHeaders(),
      },
      body: JSON.stringify({
        jsonrpc: '2.0',
        id: 4,
        method: 'tools/call',
        params: { name: 'get_context_pack', arguments: { query: 'sparkles icon Mote UI', max_chars: 6000 } },
      }),
    });
    expect(mcpPack.status).toBe(200);
    const packJson = (await mcpPack.json()) as {
      result: {
        isError?: boolean;
        structuredContent: { used_chars: number; budget_chars: number; memories: Array<{ title: string }> };
      };
    };
    expect(packJson.result.isError).toBeFalsy();
    expect(packJson.result.structuredContent.budget_chars).toBe(6000);
    expect(packJson.result.structuredContent.memories.some((m) => m.title.includes('Never use sparkles icon'))).toBe(true);
  });

  test('E2E-15: Home Note Cards Render Structured Miniature Previews (Headings, Code, Tables, Inline Marks)', async () => {
    // Create a rich markdown note at workspace root via API
    const createRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...apiHeaders() },
      body: JSON.stringify({
        title: 'CDP SQL Preview Spec',
        tags: ['cdp', 'sql'],
        content: [
          '## Base Query',
          '',
          'Source `cdp-tag-map.json` with **75 tags** and $N=75$.',
          '',
          '```sql',
          'SELECT base_id, label_value',
          'FROM persona_labels',
          '```',
          '',
          '| Env | Endpoint |',
          '| --- | --- |',
          '| prod | open.volcengineapi.com |',
          '',
          '- [x] Verify miniature card styles',
        ].join('\n'),
      }),
    });
    expect(createRes.status).toBe(201);

    // Navigate back to Home workspace root
    await page.getByRole('button', { name: 'Workspace' }).first().click();

    const card = page.locator('.mote-card', { hasText: 'CDP SQL Preview Spec' }).first();
    await expect(card).toBeVisible({ timeout: 10_000 });
    const preview = card.locator('[data-mote-card-preview]');
    await expect(preview).toBeVisible();
    // Structured SQL code block + miniature HTML table grid must render (not flattened plain excerpt)
    await expect(preview.locator('table')).toBeVisible({ timeout: 10_000 });
    await expect(preview).toContainText('Base Query');
    await expect(preview).toContainText('SELECT base_id, label_value');
    await expect(preview).not.toContainText('sql');

    // Also verify htmlBlock notes render real sandboxed miniature visual previews in Home Grid
    const htmlNoteRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...apiHeaders() },
      body: JSON.stringify({
        title: 'Live Architecture HTML Card',
        tags: ['design'],
        content: [
          '<!-- mote:html -->',
          '<div style="padding:16px;border-radius:12px;background:var(--mote-surface);border:1px solid var(--mote-border)">',
          '  <h3 style="margin:0 0 8px;font-size:15px">System Throughput</h3>',
          '  <div style="display:grid;grid-template-columns:1fr 1fr;gap:8px">',
          '    <div style="padding:10px;border-radius:8px;background:var(--mote-accent-soft)"><strong>99.98%</strong></div>',
          '    <div style="padding:10px;border-radius:8px;background:var(--mote-card)"><strong>12 ms</strong></div>',
          '  </div>',
          '</div>',
          '<!-- /mote:html -->',
        ].join('\n'),
      }),
    });
    expect(htmlNoteRes.status).toBe(201);

    const htmlCard = page.locator('.mote-card', { hasText: 'Live Architecture HTML Card' }).first();
    await expect(htmlCard).toBeVisible({ timeout: 10_000 });
    const htmlPreview = htmlCard.locator('[data-mote-html-preview="true"]');
    await expect(htmlPreview).toBeVisible({ timeout: 10_000 });
    const iframe = htmlPreview.locator('iframe');
    await expect(iframe).toBeVisible({ timeout: 10_000 });
    expect(await iframe.getAttribute('sandbox')).toBe('');
    const srcDoc = (await iframe.getAttribute('srcdoc')) || '';
    expect(srcDoc).toContain('System Throughput');
    expect(srcDoc).toContain('99.98%');

    await auditor.auditFrame(page, 'home-miniature-cards-light');
    if (auditor.enabled) {
      await page.evaluate(() => document.documentElement.classList.add('dark'));
      await auditor.auditFrame(page, 'home-miniature-cards-dark');
      await page.evaluate(() => document.documentElement.classList.remove('dark'));
    }

    // Verify Electron preload exposes relaunchAfterUpdate for auto-update Restart button
    const hasRelaunchBridge = await page.evaluate(() => typeof window.moteDesktop?.relaunchAfterUpdate === 'function');
    expect(hasRelaunchBridge).toBe(true);

    // Global invariant: zero uncaught page errors across the entire E2E session
    expect(pageErrors).toEqual([]);
  });

  test('E2E-16: Motion System — Sliding Glass Pills, Hover Lens Enter/Exit, 120fps Direct-DOM Resize & Directional Overlays', async () => {
    // Helper: verify SegmentedGlassPill's single sliding bubble aligns cleanly over the active button
    const assertSlidingBubbleAligned = async (groupAriaLabel: string, activeButtonName: string | RegExp) => {
      const group = page.locator(`[role="group"][aria-label="${groupAriaLabel}"]`).first();
      await expect(group).toBeVisible();
      const indicator = group.locator('.mote-glass-bubble').first();
      await expect(indicator).toBeVisible();
      const btn = group.getByRole('button', { name: activeButtonName }).first();
      await expect(btn).toHaveAttribute('aria-pressed', 'true');
      // Wait for exponential spring tail (290ms) to settle before measuring exact alignment
      await page.waitForTimeout(350);
      const indBox = await indicator.boundingBox();
      const btnBox = await btn.boundingBox();
      expect(indBox).not.toBeNull();
      expect(btnBox).not.toBeNull();
      expect(Math.abs((indBox?.x ?? 0) - (btnBox?.x ?? 0))).toBeLessThanOrEqual(2);
      expect(Math.abs((indBox?.width ?? 0) - (btnBox?.width ?? 0))).toBeLessThanOrEqual(2);
    };

    // 1. Verify unified Apple Tahoe motion CSS tokens exist on :root
    const motionTokens = await page.evaluate(() => {
      const cs = getComputedStyle(document.documentElement);
      return {
        spring: cs.getPropertyValue('--mote-ease-spring').trim(),
        snappy: cs.getPropertyValue('--mote-ease-snappy').trim(),
        durHover: cs.getPropertyValue('--mote-dur-hover').trim(),
        durNormal: cs.getPropertyValue('--mote-dur-normal').trim(),
        durSheet: cs.getPropertyValue('--mote-dur-sheet').trim(),
      };
    });
    expect(motionTokens.spring).toContain('cubic-bezier');
    expect(motionTokens.snappy).toContain('cubic-bezier');
    expect(motionTokens.durHover).toMatch(/^(220ms|0?\.22s)$/);
    expect(motionTokens.durNormal).toMatch(/^(290ms|0?\.29s)$/);
    expect(motionTokens.durSheet).toMatch(/^(340ms|0?\.34s)$/);

    // 2. Home SegmentedGlassPill glide: All <-> Favorites and Grid <-> List
    await page.getByRole('button', { name: 'Workspace' }).first().click();
    await assertSlidingBubbleAligned('Browse filter', 'All');
    await page.locator('[role="group"][aria-label="Browse filter"]').getByRole('button', { name: 'Favorites' }).click();
    await assertSlidingBubbleAligned('Browse filter', 'Favorites');
    await page.locator('[role="group"][aria-label="Browse filter"]').getByRole('button', { name: 'All' }).click();
    await assertSlidingBubbleAligned('Browse filter', 'All');

    await assertSlidingBubbleAligned('View layout', 'Grid view');
    await page.locator('[role="group"][aria-label="View layout"]').getByRole('button', { name: 'List view' }).click();
    await assertSlidingBubbleAligned('View layout', 'List view');
    await page.locator('[role="group"][aria-label="View layout"]').getByRole('button', { name: 'Grid view' }).click();
    await assertSlidingBubbleAligned('View layout', 'Grid view');

    // 3. Bottom floating Batch Select bar uses directional .mote-pop-up and closes on Esc
    await page.locator('button[aria-label="Select items"]').click();
    const batchBar = page.locator('.mote-pop-up', { hasText: 'selected' }).first();
    await expect(batchBar).toBeVisible();
    await auditor.auditFrame(page, 'home-batch-select-bar');
    await page.keyboard.press('Escape');
    await expect(batchBar).toBeHidden();

    // 4. Direct-DOM 120fps Sidebar drag resize + global cursor/iframe lock cleanup
    const sidebarAside = page.locator('aside.mote-glass-sidebar:not(.mote-glass-sidebar-floating)').first();
    await expect(sidebarAside).toBeVisible();
    const origSidebarBox = await sidebarAside.boundingBox();
    const resizer = page.locator('div[title="Drag to resize sidebar"]').first();
    const resizerBox = await resizer.boundingBox();
    expect(origSidebarBox).not.toBeNull();
    expect(resizerBox).not.toBeNull();

    const startX = (resizerBox?.x ?? 0) + (resizerBox?.width ?? 0) / 2;
    const startY = (resizerBox?.y ?? 0) + (resizerBox?.height ?? 0) / 2;
    await page.mouse.move(startX, startY);
    await page.mouse.down();
    await page.mouse.move(startX + 44, startY, { steps: 6 });
    // Verify body drag-lock is active during resize (prevents text selection & iframe event capture)
    expect(await page.evaluate(() => document.body.classList.contains('mote-resizing-col'))).toBe(true);
    await page.mouse.up();
    // Verify body drag-lock cleans up immediately on release
    expect(await page.evaluate(() => document.body.classList.contains('mote-resizing-col'))).toBe(false);
    const resizedSidebarBox = await sidebarAside.boundingBox();
    expect((resizedSidebarBox?.width ?? 0) - (origSidebarBox?.width ?? 0)).toBeGreaterThanOrEqual(30);

    // Drag sidebar back to default width cleanly
    const resizerAfter = await resizer.boundingBox();
    const backX = (resizerAfter?.x ?? 0) + (resizerAfter?.width ?? 0) / 2;
    await page.mouse.move(backX, startY);
    await page.mouse.down();
    await page.mouse.move(backX - 44, startY, { steps: 4 });
    await page.mouse.up();

    // 5. Split View direct-DOM resize + lock cleanup
    await page.keyboard.press(`${MOD}+Alt+\\`);
    const splitResizer = page.locator('div[title="Drag to resize split view"]').first();
    await expect(splitResizer).toBeVisible();
    const splitBox = await splitResizer.boundingBox();
    expect(splitBox).not.toBeNull();
    const sx = (splitBox?.x ?? 0) + (splitBox?.width ?? 0) / 2;
    const sy = (splitBox?.y ?? 0) + (splitBox?.height ?? 0) / 2;
    await page.mouse.move(sx, sy);
    await page.mouse.down();
    await page.mouse.move(sx + 60, sy, { steps: 5 });
    expect(await page.evaluate(() => document.body.classList.contains('mote-resizing-col'))).toBe(true);
    await page.mouse.up();
    expect(await page.evaluate(() => document.body.classList.contains('mote-resizing-col'))).toBe(false);
    await page.locator('button[title="Close split view"]').click();
    await expect(splitResizer).toBeHidden();

    // 6. Hover Sidebar Lens smooth GPU enter (data-open="true") AND exit unmount
    await page.keyboard.press(`${MOD}+\\`);
    const sidebarToggle = page.locator('button[title^="Sidebar ("]');
    await expect(sidebarToggle).toBeVisible();
    const toggleBefore = await sidebarToggle.boundingBox();
    await sidebarToggle.hover();
    const hoverLens = page.locator('aside.mote-sidebar-lens');
    await expect(hoverLens).toBeVisible();
    await expect(hoverLens).toHaveAttribute('data-open', 'true');
    const toggleAfter = await sidebarToggle.boundingBox();
    expect(Math.abs((toggleAfter?.x ?? 0) - (toggleBefore?.x ?? 0))).toBeLessThanOrEqual(1);
    // Move mouse away -> smooth GPU exit and clean unmount
    await page.mouse.move(800, 400);
    await expect(hoverLens).toHaveCount(0, { timeout: 2000 });
    // Re-dock cleanly
    await sidebarToggle.click();
    await expect(sidebarAside).toBeVisible();

    // 7. Centered modal sheets use .mote-sheet-in (Command Palette & Shortcuts Modal)
    await page.keyboard.press(`${MOD}+k`);
    await expect(page.locator('.mote-glass-sheet.mote-sheet-in').first()).toBeVisible();
    await auditor.auditFrame(page, 'command-palette-modal');
    await page.keyboard.press('Escape');
    await expect(page.locator('.mote-glass-sheet.mote-sheet-in')).toHaveCount(0);

    await page.keyboard.press(`${MOD}+/`);
    await expect(page.locator('.mote-glass-sheet.mote-sheet-in', { hasText: 'Shortcuts' })).toBeVisible();
    await auditor.auditFrame(page, 'shortcuts-modal');
    await page.keyboard.press('Escape');
    await expect(page.locator('.mote-glass-sheet.mote-sheet-in')).toHaveCount(0);

    // 8. Settings SegmentedGlassPill (sections + Text size) & zero-re-render scroll header fade
    await page.keyboard.press(`${MOD}+,`);
    await assertSlidingBubbleAligned('Settings sections', 'Appearance');
    await assertSlidingBubbleAligned('Text size', 'Default');
    await page.locator('[role="group"][aria-label="Text size"]').getByRole('button', { name: 'Large' }).click();
    await assertSlidingBubbleAligned('Text size', 'Large');
    await page.locator('[role="group"][aria-label="Text size"]').getByRole('button', { name: 'Default' }).click();
    await assertSlidingBubbleAligned('Text size', 'Default');

    await page.locator('[role="group"][aria-label="Settings sections"]').getByRole('button', { name: /Shortcuts/i }).click();
    await assertSlidingBubbleAligned('Settings sections', /Shortcuts/i);

    // Scroll Settings -> verify direct-DOM header fade & smooth topbar scroll-edge veil opacity
    const settingsScroll = page.locator('[data-mote-scroll="primary"]').first();
    await settingsScroll.evaluate((el) => {
      el.scrollTop = 120;
      el.dispatchEvent(new Event('scroll', { bubbles: true }));
    });
    await page.waitForTimeout(340);
    const scrollEdgeOpacity = await page.locator('.mote-topbar-scroll-edge').evaluate((el) => Number(getComputedStyle(el).opacity));
    expect(scrollEdgeOpacity).toBeGreaterThan(0.9);
    await settingsScroll.evaluate((el) => {
      el.scrollTop = 0;
      el.dispatchEvent(new Event('scroll', { bubbles: true }));
    });
    await page.waitForTimeout(340);
    const scrollEdgeTopOpacity = await page.locator('.mote-topbar-scroll-edge').evaluate((el) => Number(getComputedStyle(el).opacity));
    expect(scrollEdgeTopOpacity).toBeLessThan(0.1);

    // Return to Home & open a note to verify Find & Replace .mote-pop-in
    await page.getByRole('button', { name: 'Back' }).first().click();
    await page.getByText('Welcome to Mote').first().click();
    await expect(page.locator('.mote-prose')).toBeVisible();
    await page.keyboard.press(`${MOD}+f`);
    const findBar = page.locator('.mote-pop-in', { has: page.locator('input[placeholder="Find in note…"]') });
    await expect(findBar).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(findBar).toBeHidden();

    // 9. Whiteboard center-anchored smooth camera zoom buttons
    await page.getByText('System Architecture').first().click();
    const zoomInBtn = page.locator('button[title="Zoom in"]').first();
    await expect(zoomInBtn).toBeVisible();
    await zoomInBtn.click();
    await page.waitForTimeout(340);
    const zoomResetBtn = page.locator('button[title^="Reset to 100%"]').first();
    await expect(zoomResetBtn).not.toHaveText('100%');
    await zoomResetBtn.click();
    await page.waitForTimeout(340);
    await expect(zoomResetBtn).toHaveText('100%');

    // 10. Unified Input Focus Bloom & Collapsible Motion checks (Inbox composer, Graph search, Command Palette underline, Settings Developer Tools)
    await page.getByTestId('sidebar-inbox').click();
    const inboxComposerCard = page.locator('.mote-focus-card', { has: page.getByTestId('inbox-composer') }).first();
    await expect(inboxComposerCard).toBeVisible();
    const restShadow = await inboxComposerCard.evaluate((el) => getComputedStyle(el).boxShadow);
    await page.getByTestId('inbox-composer').focus();
    await page.waitForTimeout(260);
    const focusShadow = await inboxComposerCard.evaluate((el) => getComputedStyle(el).boxShadow);
    expect(focusShadow).not.toEqual(restShadow);

    await page.getByRole('button', { name: 'Graph' }).first().click();
    const graphSearchPill = page.locator('.mote-glass-input', { has: page.locator('input[aria-label="Search graph nodes"]') }).first();
    await expect(graphSearchPill).toBeVisible();
    const graphRestShadow = await graphSearchPill.evaluate((el) => getComputedStyle(el).boxShadow);
    await graphSearchPill.locator('input').focus();
    await page.waitForTimeout(260);
    const graphFocusShadow = await graphSearchPill.evaluate((el) => getComputedStyle(el).boxShadow);
    expect(graphFocusShadow).not.toEqual(graphRestShadow);
  });

  test('E2E-17: Sidebar Long-Title Truncation inside Expanded Folders & Pinned Note Window Page Width', async () => {
    // 1. Seed a folder with long Chinese/English child note titles via API
    const folderRes = await fetch(`${apiBaseUrl}/api/v1/folders`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({ name: 'Agent Architecture & Design Patterns' }),
    });
    expect(folderRes.ok).toBe(true);
    const createdFolder = (await folderRes.json()) as { id: string };

    const longTitle1 = 'AgentKit SDK 与 Agent Framework 的适配方案与评测总结';
    const longTitle2 = 'agentrun-sdk 与 Agent Framework 的搭配实践与架构思考';
    const n1Res = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({
        title: longTitle1,
        folder_id: createdFolder.id,
        content_json: {
          type: 'doc',
          content: [
            {
              type: 'paragraph',
              content: [
                {
                  type: 'text',
                  text: 'This paragraph verifies that a pinned desktop note window respects the configured Page Width (standard 740px, wide 960px, or full width) even when resized very wide.',
                },
              ],
            },
          ],
        },
      }),
    });
    expect(n1Res.ok).toBe(true);
    const note1 = (await n1Res.json()) as { id: string };

    const n2Res = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({ title: longTitle2, folder_id: createdFolder.id }),
    });
    expect(n2Res.ok).toBe(true);

    // Wait for SSE to show the folder, then expand it so child notes mount inside .mote-collapse
    const folderRow = page.locator(`[data-sidebar-item="true"][data-folder-id="${createdFolder.id}"]`).first();
    await expect(folderRow).toBeVisible();
    await folderRow.locator('button').first().click();
    await expect(folderRow).toHaveAttribute('data-folder-open', 'true');

    const childSpan = page.locator('aside.mote-glass-sidebar span.truncate', { hasText: longTitle1 }).first();
    await expect(childSpan).toBeVisible();
    // Wait for .mote-collapse settle (overflow: visible) — this is where the old CSS Grid blowout occurred!
    await page.waitForTimeout(360);

    const sidebarAside = page.locator('aside.mote-glass-sidebar:not(.mote-glass-sidebar-floating)').first();
    const asideBox = await sidebarAside.boundingBox();
    const childRow = childSpan.locator('xpath=ancestor::*[@data-sidebar-item="true"][1]');
    const rowBox = await childRow.boundingBox();
    const spanBoxBefore = await childSpan.boundingBox();
    expect(asideBox).not.toBeNull();
    expect(rowBox).not.toBeNull();
    expect(spanBoxBefore).not.toBeNull();

    // Geometry invariants: row & label MUST stay strictly inside the sidebar width (zero right-edge clipping!)
    expect(rowBox!.x + rowBox!.width).toBeLessThanOrEqual(asideBox!.x + asideBox!.width + 0.5);
    expect(spanBoxBefore!.x + spanBoxBefore!.width).toBeLessThanOrEqual(asideBox!.x + asideBox!.width - 6);

    const metricsBefore = await childSpan.evaluate((el) => ({
      scrollWidth: el.scrollWidth,
      clientWidth: el.clientWidth,
      textOverflow: getComputedStyle(el).textOverflow,
      overflowX: getComputedStyle(el).overflowX,
    }));
    expect(metricsBefore.textOverflow).toBe('ellipsis');
    expect(metricsBefore.overflowX).toBe('hidden');
    expect(metricsBefore.scrollWidth).toBeGreaterThan(metricsBefore.clientWidth);

    await auditor.auditFrame(page, 'sidebar-long-titles-rest', {
      clipSelector: 'aside.mote-glass-sidebar:not(.mote-glass-sidebar-floating)',
    });

    // Hovering the truncated title reveals full-title native tooltip AND causes 0pt reflow
    await childSpan.hover();
    await page.waitForTimeout(160);
    await expect(childSpan).toHaveAttribute('title', longTitle1);
    const spanBoxHover = await childSpan.boundingBox();
    expect(Math.abs(spanBoxHover!.width - spanBoxBefore!.width)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(spanBoxHover!.height - spanBoxBefore!.height)).toBeLessThanOrEqual(0.5);

    await auditor.auditFrame(page, 'sidebar-long-titles-hover', {
      clipSelector: 'aside.mote-glass-sidebar:not(.mote-glass-sidebar-floating)',
    });

    // 2. Real Pinned Note floating desktop window — widen to 1200px and verify standard / wide / full Page Width
    await fetch(`${apiBaseUrl}/api/v1/ui-prefs`, {
      method: 'PATCH',
      headers: apiHeaders(),
      body: JSON.stringify({ page_width: 'standard', note_page_widths: {} }),
    });

    const pinWinPromise = app.waitForEvent('window');
    await page.evaluate(async (id) => {
      await (window as unknown as { moteDesktop: { pinNote: (nid: string) => Promise<void> } }).moteDesktop.pinNote(id);
    }, note1.id);
    const pinWin = await pinWinPromise;
    await pinWin.waitForLoadState('domcontentloaded');
    await expect(pinWin.locator('.mote-prose')).toContainText('respects the configured Page Width');

    // Widen the real Electron BrowserWindow to 1200x720
    await app.evaluate(({ BrowserWindow }) => {
      const target = BrowserWindow.getAllWindows().find((w) => w.webContents.getURL().includes('#/pinned/'));
      if (target) {
        target.setBounds({ x: 80, y: 80, width: 1200, height: 720 });
      }
    });
    await pinWin.waitForTimeout(260);

    const stage = pinWin.locator('[data-page-width]').first();
    await expect(stage).toHaveAttribute('data-page-width', 'standard');
    const stdBox = await stage.boundingBox();
    expect(stdBox).not.toBeNull();
    expect(stdBox!.width).toBeGreaterThanOrEqual(720);
    expect(stdBox!.width).toBeLessThanOrEqual(744);
    // Optically centered inside 1200px window (left & right margins roughly equal)
    expect(Math.abs(stdBox!.x - (1200 - (stdBox!.x + stdBox!.width)))).toBeLessThanOrEqual(24);
    await auditor.auditFrame(pinWin, 'pinned-note-wide-window-standard-width');

    // Live-switch per-note width to 'wide' -> SSE updates pinned window immediately to ~960px
    await fetch(`${apiBaseUrl}/api/v1/ui-prefs`, {
      method: 'PATCH',
      headers: apiHeaders(),
      body: JSON.stringify({ note_page_widths: { [note1.id]: 'wide' } }),
    });
    await expect(stage).toHaveAttribute('data-page-width', 'wide');
    await pinWin.waitForTimeout(160);
    const wideBox = await stage.boundingBox();
    expect(wideBox!.width).toBeGreaterThanOrEqual(940);
    expect(wideBox!.width).toBeLessThanOrEqual(964);

    // Live-switch per-note width to 'full' -> stretches across window (> 1050px)
    await fetch(`${apiBaseUrl}/api/v1/ui-prefs`, {
      method: 'PATCH',
      headers: apiHeaders(),
      body: JSON.stringify({ note_page_widths: { [note1.id]: 'full' } }),
    });
    await expect(stage).toHaveAttribute('data-page-width', 'full');
    await pinWin.waitForTimeout(160);
    const fullBox = await stage.boundingBox();
    expect(fullBox!.width).toBeGreaterThan(1050);

    await pinWin.close();
  });

  test('E2E-18: Toggle Block/Heading Collapse (incl. Go/MCP Schema), Heading-to-Toggle Conversion & BlockHandleMenu Submenu Glass Isolation', async () => {
    const noteTitle = 'E2E Toggle & Submenu Glass';
    const headingText = '思想延伸：与马克思螺旋式发展观的同源与分歧';
    const bullet1Text = '历史同源：康德拉季耶夫深受马克思固定资本周期性更新启发';
    const bullet2Text = '核心分歧：长波视作创造性破坏的自我重启机制';
    const nextHeadingText = '三、多周期嵌套';
    const trailingText = '后续章节正文保持在折叠块外部';
    const goToggleSummary = 'Go/MCP 同步折叠块';
    const goToggleBody = '来自 Go 侧边栏与 MCP 结构的折叠正文';
    const toggleHeadingSummary = '可折叠三级标题';
    const toggleHeadingBody = '折叠标题内部正文';

    const seedRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({
        title: noteTitle,
        content_json: {
          type: 'doc',
          content: [
            {
              type: 'heading',
              attrs: { level: 3 },
              content: [{ type: 'text', text: headingText }],
            },
            {
              type: 'bulletList',
              content: [
                {
                  type: 'listItem',
                  content: [{ type: 'paragraph', content: [{ type: 'text', text: bullet1Text }] }],
                },
                {
                  type: 'listItem',
                  content: [{ type: 'paragraph', content: [{ type: 'text', text: bullet2Text }] }],
                },
              ],
            },
            {
              type: 'heading',
              attrs: { level: 2 },
              content: [{ type: 'text', text: nextHeadingText }],
            },
            {
              type: 'paragraph',
              content: [{ type: 'text', text: trailingText }],
            },
            {
              type: 'toggleBlock',
              attrs: { open: true },
              content: [
                {
                  type: 'toggleHeadingSummary',
                  content: [{ type: 'text', text: goToggleSummary }],
                },
                {
                  type: 'toggleHeadingContent',
                  content: [{ type: 'paragraph', content: [{ type: 'text', text: goToggleBody }] }],
                },
              ],
            },
            {
              type: 'toggleHeading',
              attrs: { level: 3, open: true },
              content: [
                {
                  type: 'toggleHeadingSummary',
                  content: [{ type: 'text', text: toggleHeadingSummary }],
                },
                {
                  type: 'toggleHeadingContent',
                  content: [{ type: 'paragraph', content: [{ type: 'text', text: toggleHeadingBody }] }],
                },
              ],
            },
          ],
        },
      }),
    });
    expect(seedRes.ok).toBe(true);

    const noteItem = page
      .locator('aside.mote-glass-sidebar [data-sidebar-item="true"]', { hasText: noteTitle })
      .first();
    await expect(noteItem).toBeVisible();
    await noteItem.click();

    const prose = page.locator('.mote-prose');
    await expect(prose).toContainText(headingText);

    // 1. Go/MCP-style toggleBlock (toggleHeadingSummary + toggleHeadingContent) collapse & expand
    const goToggle = prose.locator('.mote-toggle-block', { hasText: goToggleSummary }).first();
    await expect(goToggle).toHaveAttribute('data-toggle-open', 'true');
    await expect(goToggle.getByText(goToggleBody)).toBeVisible();

    const goTrigger = goToggle.locator('[data-toggle-trigger="true"]').first();
    await goTrigger.click();
    await expect(goToggle).toHaveAttribute('data-toggle-open', 'false');
    await expect(goTrigger).toHaveAttribute('aria-expanded', 'false');
    await expect(goToggle.getByText(goToggleBody)).not.toBeVisible();

    await goTrigger.click();
    await expect(goToggle).toHaveAttribute('data-toggle-open', 'true');
    await expect(goTrigger).toHaveAttribute('aria-expanded', 'true');
    await expect(goToggle.getByText(goToggleBody)).toBeVisible();

    // 2. toggleHeading collapse & expand with caret inside collapsible body
    const headingToggle = prose.locator('.mote-toggle-heading', { hasText: toggleHeadingSummary }).first();
    await expect(headingToggle).toHaveAttribute('data-toggle-open', 'true');
    await headingToggle.getByText(toggleHeadingBody).click();

    const headingTrigger = headingToggle.locator('[data-toggle-trigger="true"]').first();
    await headingTrigger.click();
    await expect(headingToggle).toHaveAttribute('data-toggle-open', 'false');
    await expect(headingToggle.getByText(toggleHeadingBody)).not.toBeVisible();

    await headingTrigger.click();
    await expect(headingToggle).toHaveAttribute('data-toggle-open', 'true');
    await expect(headingToggle.getByText(toggleHeadingBody)).toBeVisible();

    // 3. BlockHandleMenu "Turn into" submenu glass isolation & Heading-to-Toggle conversion
    const h3 = prose.locator('h3', { hasText: headingText }).first();
    await h3.scrollIntoViewIfNeeded();
    await h3.hover();

    const gripBtn = page.locator('button[title*="Drag to reorder"]').first();
    await expect(gripBtn).toBeVisible();
    await gripBtn.click();

    const mainMenu = page
      .locator('[data-mote-child-overlay="true"] > .mote-glass-popover', { hasText: 'Turn into' })
      .first();
    await expect(mainMenu).toBeVisible();
    await mainMenu.getByRole('button', { name: /Turn into/i }).click();

    const submenu = page.locator('[data-mote-turn-into-submenu="true"]').first();
    await expect(submenu).toBeVisible();
    await page.waitForTimeout(180);
    await auditor.auditFrame(page, 'block-handle-turn-into-submenu');

    const submenuCheck = await submenu.evaluate((el) => {
      const hasPopoverAncestor = Boolean(el.parentElement?.closest('.mote-glass-popover'));
      let hasBackdropAncestor = false;
      let anc = el.parentElement;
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
      const cs = getComputedStyle(el);
      const backdropFilter =
        cs.backdropFilter ||
        (cs as CSSStyleDeclaration & { webkitBackdropFilter?: string }).webkitBackdropFilter ||
        '';
      const subRect = el.getBoundingClientRect();
      const mainEl = el.parentElement?.querySelector('.mote-glass-popover:not([data-mote-turn-into-submenu])');
      const mainRect = mainEl ? mainEl.getBoundingClientRect() : null;
      return {
        hasPopoverAncestor,
        hasBackdropAncestor,
        backdropFilter,
        subBox: { x: subRect.x, y: subRect.y, width: subRect.width, height: subRect.height },
        mainBox: mainRect ? { x: mainRect.x, y: mainRect.y, width: mainRect.width, height: mainRect.height } : null,
        vw: window.innerWidth,
        vh: window.innerHeight,
      };
    });

    expect(submenuCheck.hasPopoverAncestor).toBe(false);
    expect(submenuCheck.hasBackdropAncestor).toBe(false);
    expect(submenuCheck.backdropFilter).toMatch(/blur\(/);
    expect(submenuCheck.mainBox).not.toBeNull();
    const { subBox, mainBox } = submenuCheck;
    expect(
      subBox.x >= mainBox!.x + mainBox!.width - 1 || subBox.x + subBox.width <= mainBox!.x + 1,
    ).toBe(true);
    expect(subBox.x).toBeGreaterThanOrEqual(0);
    expect(subBox.y).toBeGreaterThanOrEqual(0);
    expect(subBox.x + subBox.width).toBeLessThanOrEqual(submenuCheck.vw);
    expect(subBox.y + subBox.height).toBeLessThanOrEqual(submenuCheck.vh);

    // Convert H3 + its bulletList section into a Toggle List
    await submenu.getByRole('button', { name: 'Toggle List', exact: true }).click();
    await expect(submenu).toBeHidden();

    const convertedToggle = prose.locator('.mote-toggle-block', { hasText: headingText }).first();
    await expect(convertedToggle).toBeVisible();
    await expect(convertedToggle).toContainText(bullet1Text);
    await expect(convertedToggle).toContainText(bullet2Text);

    const outsideH2 = prose.locator('h2', { hasText: nextHeadingText }).first();
    await expect(outsideH2).toBeVisible();
    const h2InsideToggle = await outsideH2.evaluate((el) => Boolean(el.closest('.mote-toggle-block')));
    expect(h2InsideToggle).toBe(false);

    // Click inside converted toggle body so caret sits in content, then collapse & re-expand
    await convertedToggle.getByText(bullet1Text).click();
    const convertedTrigger = convertedToggle.locator('[data-toggle-trigger="true"]').first();
    await convertedTrigger.click();
    await expect(convertedToggle).toHaveAttribute('data-toggle-open', 'false');
    await expect(convertedToggle.getByText(bullet1Text)).not.toBeVisible();
    await expect(convertedToggle.getByText(bullet2Text)).not.toBeVisible();
    await expect(outsideH2).toBeVisible();

    await convertedTrigger.click();
    await expect(convertedToggle).toHaveAttribute('data-toggle-open', 'true');
    await expect(convertedToggle.getByText(bullet1Text)).toBeVisible();
    await expect(convertedToggle.getByText(bullet2Text)).toBeVisible();

    await page.keyboard.press(`${MOD}+s`);
  });

  test('E2E-19: Rich Editor Visual Blocks — Mermaid Portal Lightbox, Native SVG Sanitization, Callout Customizer, Table/Column Controls, Block Math & Live HTML Block', async () => {
    const richTitle = 'E2E Rich Visual Blocks';
    const seedRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({
        title: richTitle,
        content_json: {
          type: 'doc',
          content: [
            {
              type: 'callout',
              attrs: { variant: 'info', emoji: '💡' },
              content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Callout body ready for style customization' }] }],
            },
            {
              type: 'codeBlock',
              attrs: { language: 'mermaid' },
              content: [{ type: 'text', text: 'flowchart LR\n  A[Client] --> B[Sidecar]\n  B --> C[(SQLite)]' }],
            },
            {
              type: 'codeBlock',
              attrs: { language: 'svg' },
              content: [
                {
                  type: 'text',
                  text: '<svg viewBox="0 0 240 80" xmlns="http://www.w3.org/2000/svg"><script>window.__moteSvgXss = 1;</script><rect x="8" y="8" width="224" height="64" rx="12" fill="#007aff" onclick="window.__moteSvgXss = 2"/><text x="120" y="46" text-anchor="middle" fill="#ffffff" font-size="16">Native SVG Card</text></svg>',
                },
              ],
            },
            {
              type: 'table',
              content: [
                {
                  type: 'tableRow',
                  content: [
                    { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Metric' }] }] },
                    { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Value' }] }] },
                  ],
                },
                {
                  type: 'tableRow',
                  content: [
                    { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Latency' }] }] },
                    { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: '12ms' }] }] },
                  ],
                },
              ],
            },
            {
              type: 'columnList',
              attrs: { columns: 2 },
              content: [
                { type: 'column', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Left column prose' }] }] },
                { type: 'column', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Right column prose' }] }] },
              ],
            },
            {
              type: 'blockMath',
              attrs: { latex: '\\sum_{i=1}^{n} i = \\frac{n(n+1)}{2}' },
            },
            {
              type: 'htmlBlock',
              attrs: {
                html: '<div style="padding:12px;border-radius:10px;border:1px solid var(--mote-border)"><strong id="widget-label">Mote Live Widget</strong> <button id="inc-btn" type="button" onclick="window.__c=(window.__c||0)+1;document.getElementById(\'cnt\').textContent=window.__c;if(window.mote)window.mote.setState({count:window.__c});">Count: <span id="cnt">0</span></button></div>',
                state: '{}',
              },
            },
          ],
        },
      }),
    });
    expect(seedRes.ok).toBe(true);

    const noteItem = page.locator('aside.mote-glass-sidebar [data-sidebar-item="true"]', { hasText: richTitle }).first();
    await expect(noteItem).toBeVisible();
    await noteItem.click();
    const prose = page.locator('.mote-prose');
    await expect(prose).toContainText('Callout body ready for style customization');

    // 1. Callout customizer popover (Style + Tint + Emoji)
    const calloutBtn = prose.locator('button[title="Customize callout style and icon"]').first();
    await calloutBtn.click();
    await expect(page.getByRole('button', { name: 'Tip', exact: true })).toBeVisible();
    await auditor.auditFrame(page, 'callout-customizer-popover');
    await page.getByRole('button', { name: 'Tip', exact: true }).click();
    await page.locator('button[title="Green"]').first().click();
    await page.getByRole('button', { name: '🚀', exact: true }).click();
    await expect(calloutBtn).toHaveText('🚀');

    // 2. Mermaid diagram renders & Portal Lightbox zooms without clipping
    const mermaidPreview = prose.locator('[data-mote-diagram-kind="mermaid"]').first();
    await expect(mermaidPreview).toBeVisible();
    await expect(mermaidPreview.locator('svg').first()).toBeVisible();
    await mermaidPreview.click();
    const mermaidLightbox = page.locator('[data-mote-mermaid-lightbox="true"]').first();
    await expect(mermaidLightbox).toBeVisible();
    const isPortalToBody = await mermaidLightbox.evaluate((el) => el.parentElement === document.body);
    expect(isPortalToBody).toBe(true);
    const zoomReadout = mermaidLightbox.locator('button[aria-label="Reset zoom"]');
    const beforeZoomText = (await zoomReadout.textContent()) || '';
    await mermaidLightbox.locator('button[aria-label="Zoom in"]').click();
    const afterZoomText = (await zoomReadout.textContent()) || '';
    expect(parseInt(afterZoomText, 10)).toBeGreaterThan(parseInt(beforeZoomText, 10));
    await auditor.auditFrame(page, 'mermaid-portal-lightbox');
    await page.keyboard.press('Escape');
    await expect(mermaidLightbox).toBeHidden();

    // 3. Native SVG diagram renders, sanitizes <script>/onclick XSS, switches Code/Preview & opens Lightbox
    const svgPreview = prose.locator('[data-mote-diagram-kind="svg"]').first();
    await svgPreview.scrollIntoViewIfNeeded();
    await expect(svgPreview).toBeVisible();
    await expect(svgPreview.locator('svg').first()).toBeVisible();
    const svgSecurity = await page.evaluate(() => {
      const host = document.querySelector('[data-mote-diagram-kind="svg"]');
      return {
        xssFlag: (window as unknown as { __moteSvgXss?: number }).__moteSvgXss ?? null,
        scriptCount: host?.querySelectorAll('script').length ?? -1,
        onclickCount: host?.querySelectorAll('[onclick]').length ?? -1,
      };
    });
    expect(svgSecurity).toEqual({ xssFlag: null, scriptCount: 0, onclickCount: 0 });
    await svgPreview.click();
    const svgLightbox = page.locator('[data-mote-mermaid-lightbox="true"]').first();
    await expect(svgLightbox).toBeVisible();
    await auditor.auditFrame(page, 'svg-portal-lightbox');
    await page.keyboard.press('Escape');
    await expect(svgLightbox).toBeHidden();

    // 4. Table controls (+ Row below & + Col right)
    const tableCell = prose.locator('table td', { hasText: 'Latency' }).first();
    await tableCell.scrollIntoViewIfNeeded();
    await tableCell.click();
    await expect(page.getByRole('button', { name: '+ Row below' })).toBeVisible();
    await auditor.auditFrame(page, 'editor-table-controls');
    const initialRows = await prose.locator('table tr').count();
    await page.getByRole('button', { name: '+ Row below' }).click();
    expect(await prose.locator('table tr').count()).toBe(initialRows + 1);
    const initialCols = await prose.locator('table tr').first().locator('th, td').count();
    await page.getByRole('button', { name: '+ Col right' }).click();
    expect(await prose.locator('table tr').first().locator('th, td').count()).toBe(initialCols + 1);

    // 5. Multi-column controls (+ Column -> 2 to 3 columns)
    const leftCol = prose.locator('[data-mote-column="true"]', { hasText: 'Left column prose' }).first();
    await leftCol.scrollIntoViewIfNeeded();
    await leftCol.click();
    await expect(page.getByRole('button', { name: 'Equalize', exact: true })).toBeVisible();
    await auditor.auditFrame(page, 'editor-column-controls');
    expect(await prose.locator('[data-mote-column="true"]').count()).toBe(2);
    await page.locator('button', { hasText: 'Column' }).first().click();
    expect(await prose.locator('[data-mote-column="true"]').count()).toBe(3);

    // 6. Block Math renders KaTeX & opens inline LaTeX editor
    const mathBlock = prose.locator('.katex-display').first();
    await mathBlock.scrollIntoViewIfNeeded();
    await expect(mathBlock).toBeVisible();
    await mathBlock.click();
    const mathEditor = page.getByTestId('block-math-editor');
    await expect(mathEditor).toBeVisible();
    await auditor.auditFrame(page, 'editor-block-math');
    await page.keyboard.press('Escape');
    await expect(mathEditor).toBeHidden();

    // 7. Interactive HTML Block sandboxed iframe + window.mote.setState + Lightbox
    const htmlBlockHost = prose.locator('[data-mote-html-block="true"]').first();
    await htmlBlockHost.scrollIntoViewIfNeeded();
    const htmlFrame = htmlBlockHost.frameLocator('iframe').first();
    await expect(htmlFrame.locator('#widget-label')).toHaveText('Mote Live Widget');
    await htmlFrame.locator('#inc-btn').click();
    await expect(htmlFrame.locator('#cnt')).toHaveText('1');
    await htmlBlockHost.hover();
    await htmlBlockHost.locator('button[title="Expand preview"]').click();
    await auditor.auditFrame(page, 'html-block-lightbox');
    await page.keyboard.press('Escape');
  });

  test('E2E-20: Bubble Formatting Toolbar (Nested Glass), Note References Footer (Unlinked -> Backlink), Document Info, Move-to-Folder & Block Delete Undo Toast', async () => {
    const targetTitle = 'E2E Bubble Target';
    const targetRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({
        title: targetTitle,
        content_json: {
          type: 'doc',
          content: [
            { type: 'paragraph', content: [{ type: 'text', text: 'Select this phrase for bubble formatting' }] },
            { type: 'paragraph', content: [{ type: 'text', text: 'Removable second block for undo toast check' }] },
          ],
        },
      }),
    });
    expect(targetRes.ok).toBe(true);
    const targetNote = (await targetRes.json()) as { id: string };

    // Seed one linked backlink note and one unlinked mention note
    const backlinkRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({
        title: 'E2E Explicit Referrer',
        content: `Explicit link to [[${targetTitle}]] for footer check.`,
      }),
    });
    expect(backlinkRes.ok).toBe(true);

    const unlinkedRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: apiHeaders(),
      body: JSON.stringify({
        title: 'E2E Unlinked Referrer',
        content: `Plain text mention of ${targetTitle} waiting to be linked.`,
      }),
    });
    expect(unlinkedRes.ok).toBe(true);

    const targetItem = page.locator('aside.mote-glass-sidebar [data-sidebar-item="true"]', { hasText: targetTitle }).first();
    await expect(targetItem).toBeVisible();
    await targetItem.click();
    const prose = page.locator('.mote-prose');
    await expect(prose).toContainText('Select this phrase for bubble formatting');

    // 1. BubbleFormattingToolbar: select first paragraph text -> open Color popover & Turn-Into dropdown (nested-glass check!)
    const firstPara = prose.locator('p', { hasText: 'Select this phrase for bubble formatting' }).first();
    await firstPara.click({ clickCount: 3 });
    const boldBtn = page.locator('button[title^="Bold"]').first();
    await expect(boldBtn).toBeVisible();
    await boldBtn.click();
    await expect(firstPara.locator('strong')).toBeVisible();

    const colorBtn = page.locator('button[title="Text & Highlight color"]').first();
    await colorBtn.click();
    await expect(page.getByText('Text Color', { exact: true })).toBeVisible();
    await auditor.auditFrame(page, 'bubble-toolbar-color-popover');
    await colorBtn.click();

    const turnBtn = page.locator('.mote-glass button', { hasText: 'Text' }).first();
    await turnBtn.click();
    await expect(page.getByRole('button', { name: 'Heading 2', exact: true })).toBeVisible();
    await auditor.auditFrame(page, 'bubble-toolbar-turn-into');
    await turnBtn.click();

    // 2. NoteReferencesFooter: verify Backlinks (1) + Unlinked (1) -> click Link -> Backlinks (2)
    const backlinksTab = page.getByRole('button', { name: /Backlinks \(1\)/ });
    await backlinksTab.scrollIntoViewIfNeeded();
    await expect(backlinksTab).toBeVisible();
    await expect(page.getByText('E2E Explicit Referrer').last()).toBeVisible();
    const unlinkedTab = page.getByRole('button', { name: /Unlinked \(1\)/ });
    await unlinkedTab.click();
    await expect(page.getByText('E2E Unlinked Referrer').last()).toBeVisible();
    await auditor.auditFrame(page, 'note-references-footer-unlinked');
    await page.getByRole('button', { name: 'Link', exact: true }).click();
    await expect(page.getByRole('button', { name: /Backlinks \(2\)/ })).toBeVisible();

    // 3. Document Info Modal via Document actions menu
    await page.getByRole('button', { name: 'Document actions' }).click();
    await page.getByRole('button', { name: 'Document Info', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Document Info' })).toBeVisible();
    await auditor.auditFrame(page, 'document-info-modal');
    await page.keyboard.press('Escape');
    await expect(page.getByRole('heading', { name: 'Document Info' })).toBeHidden();

    // 4. MoveToFolderModal via Sidebar row "More actions" -> "Move to…" (must portal to viewport, never trapped in sidebar!)
    await targetItem.hover();
    await targetItem.getByRole('button', { name: 'More actions' }).click();
    await page.getByRole('button', { name: /Move to…/i }).click();
    const filterFolderInput = page.locator('input[placeholder="Filter folders…"]');
    await expect(filterFolderInput).toBeVisible();
    const moveSheet = page.locator('.mote-glass-sheet', { has: filterFolderInput }).first();
    const moveBox = await moveSheet.boundingBox();
    expect(moveBox).not.toBeNull();
    expect(moveBox!.width).toBeGreaterThanOrEqual(300);
    expect(moveBox!.x).toBeGreaterThan(240);
    await auditor.auditFrame(page, 'move-to-folder-modal');
    await filterFolderInput.fill('Mote Showcase');
    await moveSheet.getByRole('button', { name: /Mote Showcase/i }).first().click();
    await expect(filterFolderInput).toBeHidden();
    await expect
      .poll(async () => {
        const res = await fetch(`${apiBaseUrl}/api/v1/notes/${targetNote.id}`, { headers: apiHeaders() });
        const n = (await res.json()) as { folder_path?: string };
        return n.folder_path || '';
      })
      .toContain('Mote Showcase');

    // 5. BlockHandleMenu Delete + ToastHost Undo restores the deleted block
    const secondPara = prose.locator('p', { hasText: 'Removable second block for undo toast check' }).first();
    await secondPara.scrollIntoViewIfNeeded();
    await secondPara.hover();
    const grip = page.locator('button[title*="Drag to reorder"]').first();
    await expect(grip).toBeVisible();
    await grip.click();
    await page.getByRole('button', { name: 'Delete', exact: true }).click();
    await expect(prose).not.toContainText('Removable second block for undo toast check');
    await expect(page.getByText('Deleted block')).toBeVisible();
    await auditor.auditFrame(page, 'toast-undo-deleted-block');
    await page.getByRole('button', { name: 'Undo', exact: true }).click();
    await expect(prose).toContainText('Removable second block for undo toast check');
  });

  test('E2E-21: Collection Deep Controls — Filter, Sort, Properties, Edit Property Modal, View Options & Templates Drawer', async () => {
    const colRes = await fetch(`${apiBaseUrl}/api/v1/collections`, {
      method: 'POST',
      headers: { ...apiHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: 'E2E Metrics Board', template: 'tasks' }),
    });
    expect(colRes.ok).toBe(true);
    const col = (await colRes.json()) as { id: string };

    // Add a numeric Score property and 3 records
    const scorePropRes = await fetch(`${apiBaseUrl}/api/v1/collections/${col.id}/properties`, {
      method: 'POST',
      headers: { ...apiHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: 'Score', type: 'number' }),
    });
    expect(scorePropRes.ok).toBe(true);

    for (const rec of [
      { title: 'Alpha Metric', properties: { Score: 10 } },
      { title: 'Beta Metric', properties: { Score: 90 } },
      { title: 'Gamma Metric', properties: { Score: 50 } },
    ]) {
      const r = await fetch(`${apiBaseUrl}/api/v1/collections/${col.id}/records`, {
        method: 'POST',
        headers: { ...apiHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify(rec),
      });
      expect(r.ok).toBe(true);
    }

    const colItem = page.locator('aside.mote-glass-sidebar [data-sidebar-item="true"]', { hasText: 'E2E Metrics Board' }).first();
    await expect(colItem).toBeVisible();
    await colItem.click();
    await expect(page.getByText('Alpha Metric').first()).toBeVisible();
    await expect(page.getByText('Beta Metric').first()).toBeVisible();

    // 1. FilterPopover: add a rule filtering Title contains "Beta" -> only Beta Metric visible -> Clear all
    await page.locator('main').getByRole('button', { name: 'Filter', exact: true }).click();
    await page.getByRole('button', { name: /Add filter/i }).click();
    const filterPop = page.locator('.mote-glass-popover', { hasText: 'Filters' }).first();
    await expect(filterPop).toBeVisible();
    await filterPop.locator('select').first().selectOption('__title__');
    const filterValInput = filterPop.locator('input').first();
    await filterValInput.fill('Beta');
    await auditor.auditFrame(page, 'collection-filter-popover');
    await expect(page.getByText('Beta Metric').first()).toBeVisible();
    await expect(page.getByText('Alpha Metric')).toHaveCount(0);
    await filterPop.getByRole('button', { name: 'Clear all', exact: true }).click();
    await expect(page.getByText('Alpha Metric').first()).toBeVisible();
    await page.keyboard.press('Escape');

    // 2. SortPopover: add sort by Score descending -> Beta Metric (90) comes before Alpha Metric (10)
    await page.locator('main').getByRole('button', { name: 'Sort', exact: true }).click();
    const sortPop = page.locator('.mote-glass-popover', { hasText: 'Add sort' }).first();
    await expect(sortPop).toBeVisible();
    await sortPop.getByRole('button', { name: /Add sort/i }).click();
    const sortSelects = sortPop.locator('select');
    await sortSelects.nth(0).selectOption({ label: 'Score' });
    await sortSelects.nth(1).selectOption('desc');
    await auditor.auditFrame(page, 'collection-sort-popover');
    await page.keyboard.press('Escape');

    // 3. PropertiesPopover -> EditPropertyModal
    await page.getByRole('button', { name: 'Properties', exact: true }).click();
    const propsPop = page.locator('.mote-glass-popover', { hasText: 'Properties in view' }).first();
    await expect(propsPop).toBeVisible();
    await auditor.auditFrame(page, 'collection-properties-popover');
    await propsPop.getByRole('button', { name: 'Score', exact: true }).click();
    await expect(page.getByText('Edit Property', { exact: true })).toBeVisible();
    await auditor.auditFrame(page, 'collection-edit-property-modal');
    await page.keyboard.press('Escape');

    // 4. Active View Tab -> ViewOptionsPopover
    const activeTab = page.locator('button[data-active-view-tab="true"]').first();
    await activeTab.click();
    await expect(page.getByText('Layout', { exact: true }).first()).toBeVisible();
    await auditor.auditFrame(page, 'collection-view-options-popover');
    await page.keyboard.press('Escape');

    // 5. SplitNewRecordButton -> Templates Dropdown -> CollectionTemplateEditorDrawer
    await page.getByRole('button', { name: 'Collection templates', exact: true }).click();
    await expect(page.getByText('Templates', { exact: true })).toBeVisible();
    await auditor.auditFrame(page, 'collection-templates-popover');
    await page.getByRole('button', { name: /New template/i }).click();
    await expect(page.getByText('New Collection Template', { exact: true })).toBeVisible();
    await page.locator('input[placeholder="e.g., Sprint Task, Meeting Notes…"]').fill('Incident Report');
    await page.locator('input[placeholder="e.g., Standup — @Today"]').fill('Incident — @Today');
    await auditor.auditFrame(page, 'collection-template-editor-drawer');
    await page.getByRole('button', { name: 'Save Template', exact: true }).click();
    await expect(page.getByText('New Collection Template', { exact: true })).toBeHidden();
  });

  test('E2E-22: Whiteboard Sub-Components — NoteCardPickerModal, Canvas Zoom Controls & Context Menu', async () => {
    const wbRes = await fetch(`${apiBaseUrl}/api/v1/whiteboards`, {
      method: 'POST',
      headers: { ...apiHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify({ title: 'E2E Canvas Subcomponents' }),
    });
    expect(wbRes.ok).toBe(true);

    const wbItem = page.locator('aside.mote-glass-sidebar [data-sidebar-item="true"]', { hasText: 'E2E Canvas Subcomponents' }).first();
    await expect(wbItem).toBeVisible();
    await wbItem.click();
    await expect(page.locator('button[title="Attach note (N)"]')).toBeVisible();

    // 1. Open NoteCardPickerModal, search & attach a note to Canvas
    await page.locator('button[title="Attach note (N)"]').click();
    const pickerDialog = page.getByRole('dialog', { name: 'Attach Note to Canvas' });
    await expect(pickerDialog).toBeVisible();
    const searchInput = pickerDialog.locator('input[placeholder*="Search notes"]');
    await searchInput.fill('E2E Architecture Note');
    await auditor.auditFrame(page, 'whiteboard-note-card-picker');
    await pickerDialog.locator('input.mote-checkbox').first().click();
    await pickerDialog.getByRole('button', { name: /Attach/i }).last().click();
    await expect(pickerDialog).toBeHidden();

    // 2. CanvasZoomPill zoom in & zoom out controls
    const zoomInBtn = page.locator('button[title="Zoom in"]').first();
    const zoomOutBtn = page.locator('button[title="Zoom out"]').first();
    await expect(zoomInBtn).toBeVisible();
    await zoomInBtn.click();
    await zoomInBtn.click();
    await zoomOutBtn.click();

    // 3. Right-click canvas background to open CanvasContextMenu
    const canvas = page.locator('svg[data-mote-canvas="true"]').first();
    await expect(canvas).toBeVisible();
    const box = await canvas.boundingBox();
    expect(box).not.toBeNull();
    await page.mouse.click(box!.x + box!.width * 0.75, box!.y + box!.height * 0.5, { button: 'right' });
    await page.waitForTimeout(140);
    await auditor.auditFrame(page, 'whiteboard-context-menu');
    await page.keyboard.press('Escape');
  });

  test('E2E-23: Global Chrome Modals & Lifecycle — QuickCreateMenu, ShortcutsModal, SkillBundleSwitcher & TrashTab AlertDialog', async () => {
    // 1. QuickCreateMenu triggered from a Sidebar folder hover "+" button
    const folderRow = page.locator('aside.mote-glass-sidebar [data-sidebar-item="true"][data-folder-id]').first();
    await expect(folderRow).toBeVisible();
    const fid = await folderRow.getAttribute('data-folder-id');
    expect(fid).toBeTruthy();
    await folderRow.hover();
    await page.getByTestId(`sidebar-folder-add-${fid}`).click();
    await expect(page.getByRole('button', { name: /Canvas/i }).first()).toBeVisible();
    await auditor.auditFrame(page, 'sidebar-quick-create-menu');
    await page.keyboard.press('Escape');

    // 2. ShortcutsModal via Command Palette
    await page.keyboard.press(`${MOD}+k`);
    const cmdInput = page.locator('input[placeholder*="Search notes"]');
    await expect(cmdInput).toBeVisible();
    await cmdInput.fill('>Keyboard Shortcuts');
    await cmdInput.press('Enter');
    const shortcutsDialog = page.getByRole('dialog', { name: 'Shortcuts' });
    await expect(shortcutsDialog).toBeVisible();
    await auditor.auditFrame(page, 'shortcuts-modal');
    await page.keyboard.press('Escape');
    await expect(shortcutsDialog).toBeHidden();

    // 3. SkillBundleSwitcher inside multi-file "mote" skill bundle
    await page.getByTestId('sidebar-skills').click();
    await expect(page.getByTestId('skill-card-mote')).toBeVisible();
    await page.getByTestId('skill-card-mote').click();
    const bundleTrigger = page.getByTestId('skill-bundle-switcher');
    await expect(bundleTrigger).toBeVisible();
    await bundleTrigger.click();
    const bundleMenu = page.getByTestId('skill-bundle-menu');
    await expect(bundleMenu).toBeVisible();
    await expect(bundleMenu.getByText('references/commands.md')).toBeVisible();
    await auditor.auditFrame(page, 'skill-bundle-switcher-menu');
    await bundleMenu.getByRole('button', { name: /references\/commands\.md/i }).click();
    await expect(bundleMenu).toBeHidden();

    // 4. TrashTab + AlertDialog: soft-delete 2 notes, restore 1, permanently delete 1 via AlertDialog
    const trashTitles = ['E2E Trash Restore Me', 'E2E Trash Delete Forever'];
    const trashIds: string[] = [];
    for (const t of trashTitles) {
      const cr = await fetch(`${apiBaseUrl}/api/v1/notes`, {
        method: 'POST',
        headers: { ...apiHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ title: t, content: `Body for ${t}` }),
      });
      expect(cr.ok).toBe(true);
      const n = (await cr.json()) as { id: string };
      trashIds.push(n.id);
      const del = await fetch(`${apiBaseUrl}/api/v1/notes/${n.id}`, {
        method: 'DELETE',
        headers: apiHeaders(),
      });
      expect(del.ok).toBe(true);
    }

    const trashBtn = page.locator('aside.mote-glass-sidebar button[aria-label^="Trash"]').first();
    await expect(trashBtn).toBeVisible();
    await trashBtn.click();
    await expect(page.getByText('E2E Trash Restore Me')).toBeVisible();
    await expect(page.getByText('E2E Trash Delete Forever')).toBeVisible();
    await auditor.auditFrame(page, 'settings-trash-tab');

    // Restore first item -> disappears from Trash main list and reappears in Sidebar
    const restoreRow = page.locator('main div.flex.items-center.justify-between', { hasText: 'E2E Trash Restore Me' }).first();
    await restoreRow.getByRole('button', { name: 'Restore', exact: true }).click();
    await expect(page.locator('main').getByText('E2E Trash Restore Me')).toBeHidden();
    await expect(page.locator('aside.mote-glass-sidebar').getByText('E2E Trash Restore Me')).toBeVisible();

    // Permanently delete second item via AlertDialog (Cancel must be auto-focused for safety!)
    const permRow = page.locator('main div.flex.items-center.justify-between', { hasText: 'E2E Trash Delete Forever' }).first();
    await permRow.getByRole('button', { name: 'Delete permanently', exact: true }).click();
    const alertDialog = page.getByRole('alertdialog');
    await expect(alertDialog).toBeVisible();
    await expect(alertDialog.getByRole('button', { name: 'Cancel', exact: true })).toBeFocused();
    await auditor.auditFrame(page, 'trash-delete-alert-dialog');
    await alertDialog.getByRole('button', { name: 'Delete permanently', exact: true }).click();
    await expect(alertDialog).toBeHidden();
    await expect(page.locator('main').getByText('E2E Trash Delete Forever')).toBeHidden();
  });

  test('E2E-24: Notion-grade Editor Flow — Native Block Undo, + Opens Slash Menu, Toggle/Callout Keyboard Flow, Table Tab Auto-Row, Paste-URL Link & Unified Bubble Turn Into', async () => {
    const p0Title = 'E2E P0 Notion Editor Flow';
    const seedRes = await fetch(`${apiBaseUrl}/api/v1/notes`, {
      method: 'POST',
      headers: { ...apiHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify({
        title: p0Title,
        content_json: {
          type: 'doc',
          content: [
            { type: 'paragraph', content: [{ type: 'text', text: 'Alpha block' }] },
            { type: 'paragraph', content: [{ type: 'text', text: 'Beta block' }] },
            { type: 'paragraph', content: [{ type: 'text', text: 'Select linkword to hyperlink' }] },
            {
              type: 'table',
              content: [
                {
                  type: 'tableRow',
                  content: [
                    { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Col A' }] }] },
                    { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Col B' }] }] },
                  ],
                },
                {
                  type: 'tableRow',
                  content: [
                    { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'R1C1' }] }] },
                    { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'R1C2' }] }] },
                  ],
                },
              ],
            },
          ],
        },
      }),
    });
    expect(seedRes.ok).toBe(true);

    // Open seeded note from Sidebar (ensure sidebar is visible if running test in isolation)
    if (!(await page.locator('aside.mote-glass-sidebar').isVisible())) {
      await page.keyboard.press(`${MOD}+\\`);
    }
    const noteItem = page.locator('aside.mote-glass-sidebar [data-sidebar-item="true"]', { hasText: p0Title }).first();
    await expect(noteItem).toBeVisible();
    await noteItem.click();
    const prose = page.locator('.mote-prose');
    await expect(prose).toContainText('Alpha block');
    await expect(prose).toContainText('Beta block');

    // 1. P0-1: BlockHandleMenu Move down & Duplicate preserve native Cmd/Ctrl+Z undo
    const alphaP = prose.locator(':scope > p', { hasText: 'Alpha block' }).first();
    await alphaP.hover();
    const gripBtn = page.locator('button[title*="Drag to reorder"]').first();
    await expect(gripBtn).toBeVisible();
    await gripBtn.click();
    const blockMenu = page.locator('[data-mote-child-overlay="true"] > .mote-glass-popover').first();
    await expect(blockMenu).toBeVisible();
    await blockMenu.getByRole('button', { name: /Move down/i }).click();
    await expect(prose.locator(':scope > p').nth(0)).toHaveText('Beta block');
    await expect(prose.locator(':scope > p').nth(1)).toHaveText('Alpha block');

    await page.keyboard.press(`${MOD}+z`);
    await expect(prose.locator(':scope > p').nth(0)).toHaveText('Alpha block');
    await expect(prose.locator(':scope > p').nth(1)).toHaveText('Beta block');

    await alphaP.hover();
    await expect(gripBtn).toBeVisible();
    await gripBtn.click();
    await expect(blockMenu).toBeVisible();
    await blockMenu.getByRole('button', { name: /Duplicate/i }).click();
    await expect(prose.locator(':scope > p', { hasText: 'Alpha block' })).toHaveCount(2);

    await page.keyboard.press(`${MOD}+z`);
    await expect(prose.locator(':scope > p', { hasText: 'Alpha block' })).toHaveCount(1);

    // 2. P0-3 (+ opens Slash Menu) + P0-2 (Toggle empty summary -> Enter into body -> double-Enter escape -> Backspace unwrap)
    const betaP = prose.locator(':scope > p', { hasText: 'Beta block' }).first();
    await betaP.hover();
    const plusBtn = page.locator('button[title^="Insert block below"]').first();
    await expect(plusBtn).toBeVisible();
    await plusBtn.click();

    const slashToggleBtn = page.getByRole('button', { name: /Toggle List/i }).first();
    await expect(slashToggleBtn).toBeVisible();
    await auditor.auditFrame(page, 'p0-plus-opens-slash-menu');
    await slashToggleBtn.click();

    const toggleBlock = prose.locator('.mote-toggle-block').first();
    await expect(toggleBlock).toBeVisible();
    await expect(toggleBlock).not.toContainText('Toggle title');

    // Immediate typing goes directly into empty summary
    await page.keyboard.type('Sprint Toggle');
    await expect(toggleBlock.locator('[data-toggle-summary]')).toContainText('Sprint Toggle');

    // Enter inside summary jumps into body
    await page.keyboard.press('Enter');
    await page.keyboard.type('Toggle inner detail');
    await expect(toggleBlock.locator('[data-toggle-block-content]')).toContainText('Toggle inner detail');

    // Double-Enter on trailing empty line escapes toggle into a sibling paragraph
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    await page.keyboard.type('Escaped after toggle');
    const escapedToggleP = prose.locator(':scope > p', { hasText: 'Escaped after toggle' }).first();
    await expect(escapedToggleP).toBeVisible();

    // Callout double-Enter escape via Slash Menu
    await page.keyboard.press('Enter');
    await page.keyboard.type('/callout');
    const slashCalloutBtn = page.getByRole('button', { name: /Callout/i }).first();
    await expect(slashCalloutBtn).toBeVisible();
    await slashCalloutBtn.click();
    await page.keyboard.type('Callout inner detail');
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    await page.keyboard.type('Escaped after callout');
    const escapedCalloutP = prose.locator(':scope > p', { hasText: 'Escaped after callout' }).first();
    await expect(escapedCalloutP).toBeVisible();
    const calloutStillHasInner = prose.locator('[data-callout="true"]', { hasText: 'Callout inner detail' }).first();
    await expect(calloutStillHasInner).toBeVisible();
    await expect(calloutStillHasInner).not.toContainText('Escaped after callout');

    // Backspace at start of toggle summary unwraps toggle while preserving summary + body text
    const toggleSummary = toggleBlock.locator('[data-toggle-summary]').first();
    await toggleSummary.click();
    await page.keyboard.press(process.platform === 'darwin' ? 'Meta+ArrowLeft' : 'Home');
    await page.keyboard.press('Backspace');
    await expect(prose.locator('.mote-toggle-block')).toHaveCount(0);
    await expect(prose.locator(':scope > p', { hasText: 'Sprint Toggle' }).first()).toBeVisible();
    await expect(prose.locator(':scope > p', { hasText: 'Toggle inner detail' }).first()).toBeVisible();

    // 3. P0-2: Table Tab in bottom-right last cell auto-appends a new row
    const table = prose.locator('table').first();
    await table.scrollIntoViewIfNeeded();
    await expect(table.locator('tr')).toHaveCount(2);
    const lastCell = table.locator('td', { hasText: 'R1C2' }).first();
    await lastCell.click();
    await page.keyboard.press('Tab');
    await expect(table.locator('tr')).toHaveCount(3);
    await page.keyboard.type('R2C1');
    await expect(table.locator('tr').nth(2)).toContainText('R2C1');

    // 4. P0-3: Pasting a single URL over selected text wraps it into a hyperlink
    const linkPara = prose.locator(':scope > p', { hasText: 'Select linkword to hyperlink' }).first();
    await linkPara.scrollIntoViewIfNeeded();
    await linkPara.click();
    await page.evaluate(() => {
      const p = Array.from(document.querySelectorAll('.mote-prose.ProseMirror > p')).find((el) =>
        el.textContent?.includes('Select linkword to hyperlink'),
      );
      if (!p) throw new Error('linkword paragraph not found');
      const walker = document.createTreeWalker(p, NodeFilter.SHOW_TEXT);
      const tn = walker.nextNode() as Text | null;
      if (!tn || !tn.textContent) throw new Error('text node not found');
      const idx = tn.textContent.indexOf('linkword');
      const range = document.createRange();
      range.setStart(tn, idx);
      range.setEnd(tn, idx + 'linkword'.length);
      const sel = window.getSelection();
      sel?.removeAllRanges();
      sel?.addRange(range);
    });
    await page.waitForTimeout(100);
    await app.evaluate(({ clipboard }) => {
      clipboard.writeText('https://example.com/p0-spec');
    });
    await page.keyboard.press(`${MOD}+v`);
    const createdLink = linkPara.locator('a[href="https://example.com/p0-spec"]');
    await expect(createdLink).toBeVisible();
    await expect(createdLink).toHaveText('linkword');

    // 5. P0-3: Unified Turn into inside BubbleFormattingToolbar includes Toggle List & Callout
    const betaForBubble = prose.locator(':scope > p', { hasText: 'Beta block' }).first();
    await betaForBubble.scrollIntoViewIfNeeded();
    await betaForBubble.click();
    await page.evaluate(() => {
      const p = Array.from(document.querySelectorAll('.mote-prose.ProseMirror > p')).find(
        (el) => el.textContent?.trim() === 'Beta block',
      );
      if (!p) throw new Error('Beta block not found');
      const range = document.createRange();
      range.selectNodeContents(p);
      const sel = window.getSelection();
      sel?.removeAllRanges();
      sel?.addRange(range);
    });
    const bubbleTurnBtn = page.locator('div.fixed.z-40.mote-glass button', { hasText: /^Text$/ }).first();
    await expect(bubbleTurnBtn).toBeVisible();
    await bubbleTurnBtn.click();
    const bubbleTurnMenu = bubbleTurnBtn.locator('..').locator('.mote-glass-popover').first();
    await expect(bubbleTurnMenu).toBeVisible();
    await expect(bubbleTurnMenu.getByRole('button', { name: 'Toggle List', exact: true })).toBeVisible();
    await expect(bubbleTurnMenu.getByRole('button', { name: 'Callout', exact: true })).toBeVisible();
    await auditor.auditFrame(page, 'p0-bubble-turn-into');
    await bubbleTurnMenu.getByRole('button', { name: 'Callout', exact: true }).click();
    await expect(prose.locator('[data-callout="true"]', { hasText: 'Beta block' }).first()).toBeVisible();

    await page.keyboard.press(`${MOD}+s`);

    // Final global invariants: zero page errors, zero console errors, and zero geometric/visual regressions across all 24 tests!
    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
    expect(auditor.getViolations()).toEqual([]);
  });
});

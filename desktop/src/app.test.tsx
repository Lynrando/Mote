import React from 'react';
import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import { parseMoteDeepLink } from './state/useWorkspace';
import { computeLineDiff, folderToneForID, formatHumanDate, resolveTemplateTitle, tagColorClass, unwrapPropValue } from './utils/format';
import {
  DEFAULT_SHORTCUTS,
  collectActiveShortcuts,
  formatAcceleratorTokens,
  friendlySyncError,
  matchesShortcutEvent,
  parseRecordedShortcut,
  resolveShortcut,
} from './utils/shortcuts';
import {
  OPTION_COLOR_CLASSES,
  SYS_PROP_EDITED,
  applyViewFilters,
  applyViewSorts,
  formatFilterOperatorLabel,
  formatFilterValueLabel,
  normalizeSystemPropId,
  parseViewFilterConfig,
  parseViewSortRules,
  parseVisiblePropsConfig,
  resolveOptionColorClass,
  resolveOptionDotClass,
} from './views/collections/collectionQuery';
import { MoteApiClient } from './api/client';
import { MiniNotePreview } from './components/MiniNotePreview';
import { SegmentedGlassPill } from './components/SegmentedGlassPill';
import {
  adaptSvgForDarkMode,
  alignElements,
  buildArrowheadPath,
  buildConnectorPath,
  distributeElements,
  isLikelyMermaidSource,
  wrapSvgText,
} from './views/whiteboard/canvasEngine';
import type { WhiteboardElement } from './types/mote';

describe('Mote Electron Frontend Core', () => {
  it('parses mote:// deep links across all surfaces and split flag', () => {
    expect(parseMoteDeepLink('mote://note/abc123?split=1')).toEqual({
      route: { kind: 'note', noteId: 'abc123', heading: undefined, blockId: undefined },
      split: true,
    });
    expect(parseMoteDeepLink('mote://note/abc123?block=blk-7#Architecture')).toEqual({
      route: { kind: 'note', noteId: 'abc123', heading: 'Architecture', blockId: 'blk-7' },
      split: false,
    });
    expect(parseMoteDeepLink('mote://collection/col-1?view=v2&row=r9')).toEqual({
      route: { kind: 'collection', collectionId: 'col-1', viewId: 'v2', recordId: 'r9' },
      split: false,
    });
    expect(parseMoteDeepLink('mote://board/wb-9')).toEqual({
      route: { kind: 'whiteboard', whiteboardId: 'wb-9' },
      split: false,
    });
    expect(parseMoteDeepLink('mote://graph?note=n42')).toEqual({
      route: { kind: 'graph', focusId: 'n42' },
      split: false,
    });
    expect(parseMoteDeepLink('https://example.com')).toBeNull();
  });

  it('resolves @Today/@Time/@Weekday template tokens and computes diffs', () => {
    const title = resolveTemplateTitle('Standup @Today (@Weekday)');
    expect(title).toMatch(/^Standup \d{4}-\d{2}-\d{2} \([A-Za-z]+\)$/);

    const diff = computeLineDiff('a\nb\nc', 'a\nx\nc\nd');
    expect(diff.some((l) => l.kind === 'del' && l.text === 'b')).toBe(true);
    expect(diff.some((l) => l.kind === 'add' && l.text === 'x')).toBe(true);
    expect(diff.some((l) => l.kind === 'add' && l.text === 'd')).toBe(true);
  });

  it('produces deterministic chromatic tag classes, human dates, semantic priority pills, and unwraps values', () => {
    expect(tagColorClass('architecture')).toBe(tagColorClass('architecture'));
    expect(unwrapPropValue('{"t":"select","v":"Done"}')).toBe('Done');
    expect(unwrapPropValue('"hello"')).toBe('hello');
    expect(formatHumanDate('@Today')).toEqual({ label: '@Today', tone: 'today' });
    expect(formatHumanDate('2099-12-18').label).toBe('Dec 18, 2099');
    expect(resolveOptionColorClass('slate', 'P0')).toBe(OPTION_COLOR_CLASSES.rose);
    expect(resolveOptionColorClass('slate', 'P1')).toBe(OPTION_COLOR_CLASSES.amber);
    expect(resolveOptionColorClass('red', 'Urgent')).toBe(OPTION_COLOR_CLASSES.red);
    expect(resolveOptionDotClass('blue', 'Article')).toContain('#007aff');
    expect(folderToneForID('folder-1', false).pocketBottom).toBeTruthy();
    expect(formatAcceleratorTokens('CommandOrControl+Shift+N').length).toBe(3);
    expect(friendlySyncError('wrong passphrase')).toMatch(/Passphrase or recovery key/i);
    // Regression: Go default visible_props_json = "[]" means show ALL properties (never hide all)
    const vis = parseVisiblePropsConfig(
      { id: 'v1', database_id: 'd1', name: 'Table', view_type: 'table', visible_props_json: '[]', filter_json: '{}', sort_json: '[]', sort_order: 'a0', created_at: 0, updated_at: 0 },
      [{ id: 'p1', database_id: 'd1', name: 'Status', type: 'status', config_json: '{}', sort_order: 'a0', created_at: 0, updated_at: 0 }],
    );
    expect(vis.hidden).toEqual([]);
    expect(vis.order).toEqual(['p1']);
  });

  it('builds blob URLs cleanly on MoteApiClient and propagates session token', () => {
    const client = new MoteApiClient('http://127.0.0.1:5230/');
    expect(client.blobUrl('deadbeef', 400)).toBe('http://127.0.0.1:5230/api/v1/blobs/deadbeef?thumb=w400');
    client.setToken('tok-abc');
    expect(client.blobUrl('deadbeef', 400)).toBe('http://127.0.0.1:5230/api/v1/blobs/deadbeef?thumb=w400&token=tok-abc');
    expect(client.blobUrl('deadbeef')).toBe('http://127.0.0.1:5230/api/v1/blobs/deadbeef?token=tok-abc');
  });

  it('normalizes Go workspace property_definitions into properties on MoteApiClient', async () => {
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async () =>
      new Response(
        JSON.stringify({
          notes: [],
          folders: [],
          databases: [{ id: 'db1', name: 'Roadmap' }],
          property_definitions: [{ id: 'p1', database_id: 'db1', name: 'Status', type: 'status' }],
          views: [],
          property_values: [],
          templates: [],
          whiteboards: [],
          tags: [],
        }),
        { status: 200, headers: { 'content-type': 'application/json' } },
      )) as unknown as typeof fetch;
    try {
      const client = new MoteApiClient('http://127.0.0.1:5230');
      const ws = await client.getWorkspace();
      expect(ws.properties).toHaveLength(1);
      expect(ws.properties[0].name).toBe('Status');
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  it('enforces zero sparkles icon usage across the entire desktop frontend', () => {
    const srcRoot = path.resolve(__dirname);
    const walk = (dir: string): string[] => {
      const out: string[] = [];
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) out.push(...walk(full));
        else if (/\.(ts|tsx)$/.test(entry.name) && !entry.name.endsWith('.test.tsx')) out.push(full);
      }
      return out;
    };
    for (const file of walk(srcRoot)) {
      const text = fs.readFileSync(file, 'utf8');
      expect(text, `Forbidden sparkles icon found in ${file}`).not.toMatch(/\bSparkles\b/);
    }
  });

  it('renders structured miniature note preview blocks (headings, code, table, inline marks, tasks)', () => {
    const { container } = render(
      <MiniNotePreview
        blobUrl={(sha) => `/api/v1/blobs/${sha}`}
        blocks={[
          { kind: 'heading', level: 2, text: 'Base Query' },
          {
            kind: 'paragraph',
            text: 'Use cdp_tags and API Docs',
            inlines: [
              { text: 'Use ' },
              { text: 'cdp_tags', code: true },
              { text: ' and ' },
              { text: 'API Docs', note_link: true },
            ],
          },
          { kind: 'code', variant: 'sql', text: 'SELECT base_id\nFROM persona_labels' },
          {
            kind: 'table',
            table_rows: 2,
            table_cols: 2,
            table_cells: [
              ['Key', 'Value'],
              ['env', 'prod'],
            ],
          },
          { kind: 'task', checked: true, text: 'Ship structured previews' },
          { kind: 'callout', variant: 'tip', text: 'Zero workspace payload bloat' },
        ]}
      />,
    );
    expect(container.textContent).toContain('Base Query');
    expect(container.textContent).toContain('SELECT base_id');
    expect(container.textContent).not.toContain('sql');
    expect(container.querySelector('table')).not.toBeNull();
    expect(container.querySelectorAll('table tr')).toHaveLength(2);
    expect(container.textContent).toContain('Ship structured previews');
    expect(container.textContent).toContain('Zero workspace payload bloat');
  });

  it('renders live sandboxed miniature previews for htmlBlock (static, scripted, and text fallback)', () => {
    const { container } = render(
      <MiniNotePreview
        isDark={true}
        blobUrl={(sha) => `/api/v1/blobs/${sha}`}
        blocks={[
          {
            kind: 'html',
            text: 'Static KPI Card',
            html: '<div class="kpi"><img src="assets/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"/><span>99.9%</span></div>',
            html_height: 160,
          },
          {
            kind: 'html',
            text: 'Scripted Chart',
            html: '<canvas id="c"></canvas><script>window.mote.getTheme()</script>',
            html_state: '{"mode":"bar"}',
            html_height: 220,
          },
          {
            kind: 'html',
            text: 'Oversized HTML Fallback',
            variant: 'Summary line when html omitted',
          },
        ]}
      />,
    );
    const iframes = container.querySelectorAll('iframe');
    expect(iframes).toHaveLength(2);
    // Static HTML uses sandbox="" (zero JS overhead) and rewrites local CAS assets + dark theme
    expect(iframes[0].getAttribute('sandbox')).toBe('');
    const staticDoc = iframes[0].getAttribute('srcdoc') || '';
    expect(staticDoc).toContain('/api/v1/blobs/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef');
    expect(staticDoc).toContain('data-theme="dark"');
    // Scripted HTML uses sandbox="allow-scripts" with read-only window.mote shim and serialized state
    expect(iframes[1].getAttribute('sandbox')).toBe('allow-scripts');
    const scriptDoc = iframes[1].getAttribute('srcdoc') || '';
    expect(scriptDoc).toContain('"mode":"bar"');
    expect(scriptDoc).toContain('window.mote=');
    // 3rd block without html payload falls back cleanly to summary chip
    expect(container.textContent).toContain('Oversized HTML Fallback');
    expect(container.textContent).toContain('Summary line when html omitted');
  });

  it('renders SegmentedGlassPill with accessible toggle-group semantics and selection callbacks', () => {
    let selected = 'all';
    const { getByRole, rerender } = render(
      <SegmentedGlassPill
        ariaLabel="Browse filter"
        value={selected}
        onChange={(next) => {
          selected = next;
        }}
        options={[
          { id: 'all', label: 'All' },
          { id: 'favorites', label: 'Favorites' },
        ]}
      />,
    );
    const allBtn = getByRole('button', { name: 'All' });
    const favBtn = getByRole('button', { name: 'Favorites' });
    expect(allBtn.getAttribute('aria-pressed')).toBe('true');
    expect(favBtn.getAttribute('aria-pressed')).toBe('false');
    favBtn.click();
    expect(selected).toBe('favorites');
    rerender(
      <SegmentedGlassPill
        ariaLabel="Browse filter"
        value={selected}
        onChange={(next) => {
          selected = next;
        }}
        options={[
          { id: 'all', label: 'All' },
          { id: 'favorites', label: 'Favorites' },
        ]}
      />,
    );
    expect(getByRole('button', { name: 'Favorites' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('normalizes backend system fields (__sys_edited) & neq operators and formats human-readable chips', () => {
    expect(normalizeSystemPropId('__sys_edited')).toBe(SYS_PROP_EDITED);

    const statusProp = {
      id: 'p_status',
      database_id: 'mem',
      name: 'Status',
      type: 'status' as const,
      config_json: JSON.stringify({
        options: [
          { id: 'active', label: 'Active', color: 'green' },
          { id: 'archived', label: 'Archived', color: 'slate' },
        ],
      }),
      sort_order: 'a0',
      created_at: 0,
      updated_at: 0,
    };

    const view = {
      id: 'v_active',
      database_id: 'mem',
      name: 'Active',
      view_type: 'table' as const,
      filter_json: JSON.stringify({
        conjunction: 'and',
        rules: [{ prop: 'p_status', op: 'neq', value: 'archived' }],
      }),
      sort_json: JSON.stringify([{ prop: '__sys_edited', dir: 'desc' }]),
      visible_props_json: '[]',
      sort_order: 'a0',
      created_at: 0,
      updated_at: 0,
    };

    const filterCfg = parseViewFilterConfig(view);
    const sortRules = parseViewSortRules(view);
    expect(sortRules).toEqual([{ prop: SYS_PROP_EDITED, dir: 'desc' }]);
    expect(formatFilterOperatorLabel('neq', statusProp)).toBe('is not');
    expect(formatFilterValueLabel('archived', statusProp)).toBe('Archived');

    const recs = [
      { id: 'n1', title: 'Older active', tags: [], created_at: 100, updated_at: 100 },
      { id: 'n2', title: 'Archived item', tags: [], created_at: 200, updated_at: 200 },
      { id: 'n3', title: 'Newer active', tags: [], created_at: 300, updated_at: 300 },
    ] as unknown as Parameters<typeof applyViewFilters>[0];
    const cells: Record<string, string> = { n1: 'active', n2: 'archived', n3: 'active' };
    const filtered = applyViewFilters(recs, filterCfg, [statusProp], (id) => cells[id], '');
    expect(filtered.map((r) => r.id)).toEqual(['n1', 'n3']);
    const sorted = applyViewSorts(filtered, sortRules, [statusProp], (id) => cells[id]);
    expect(sorted.map((r) => r.id)).toEqual(['n3', 'n1']);
  });

  it('enforces consistent Template icons (Files, not LayoutTemplate) and zero full-viewport blur scrims', () => {
    const srcRoot = path.resolve(__dirname);
    const walk = (dir: string): string[] => {
      const out: string[] = [];
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) out.push(...walk(full));
        else if (/\.(ts|tsx)$/.test(entry.name) && !entry.name.endsWith('.test.tsx')) out.push(full);
      }
      return out;
    };
    for (const file of walk(srcRoot)) {
      const text = fs.readFileSync(file, 'utf8');
      expect(text, `Use Files instead of LayoutTemplate in ${file}`).not.toMatch(/\bLayoutTemplate\b/);
      expect(text, `Avoid backdrop-blur scrim in ${file}`).not.toMatch(/backdrop-blur-\[2px\]/);
    }
    // LightningCSS drops standard backdrop-filter if -webkit-backdrop-filter appears after it; enforce prefix-first ordering.
    const moteCss = fs.readFileSync(path.resolve(__dirname, 'styles/mote.css'), 'utf8');
    expect(moteCss).not.toMatch(/^\s*backdrop-filter:[^\n]+\n\s*-webkit-backdrop-filter:/m);
  });

  it('serializes clear_folder and clear_parent as explicit null fields for the Go backend', async () => {
    const calls: Array<{ url: string; method?: string; body?: string }> = [];
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), method: init?.method, body: typeof init?.body === 'string' ? init.body : undefined });
      return new Response(JSON.stringify({ id: 'ok' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }) as typeof fetch;
    try {
      const api = new MoteApiClient('http://127.0.0.1:9999', 'tok');
      await api.updateNote('n1', { clear_folder: true });
      await api.updateFolder('f1', { clear_parent: true });
    } finally {
      globalThis.fetch = origFetch;
    }
    expect(JSON.parse(calls[0].body || '{}')).toEqual({ folder_id: null });
    expect(JSON.parse(calls[1].body || '{}')).toEqual({ parent_id: null });
  });

  it('resolves, matches, and validates conflicts across all editable in-app shortcuts', () => {
    expect(resolveShortcut('new_note', undefined)).toBe(DEFAULT_SHORTCUTS.new_note);
    expect(resolveShortcut('new_note', { new_note: 'CmdOrCtrl+Shift+N' })).toBe('CmdOrCtrl+Shift+N');
    expect(resolveShortcut('new_note', { new_note: '' })).toBe('');

    const ev = new KeyboardEvent('keydown', { key: 'n', code: 'KeyN', metaKey: true, shiftKey: true });
    expect(matchesShortcutEvent(ev, 'CmdOrCtrl+Shift+N')).toBe(true);
    expect(matchesShortcutEvent(ev, 'CmdOrCtrl+N')).toBe(false);

    // Dynamic conflict detection flags clash against another action but allows re-recording the same action
    const active = collectActiveShortcuts({ new_note: 'CmdOrCtrl+Shift+N' }, 'Alt+Space');
    const conflict = parseRecordedShortcut(ev, { editingId: 'command_palette', activeBindings: active });
    expect(conflict.action).toBe('error');
    expect(conflict.error).toContain('New Note');

    const selfOk = parseRecordedShortcut(ev, { editingId: 'new_note', activeBindings: active });
    expect(selfOk.action).toBe('commit');
  });

  it('adapts Go SVG dark-mode palette without double-mapping, wraps CJK text, and aligns/distributes canvas nodes', () => {
    // Go SVG emits #1f2329 for default ink text/strokes, #ffffff for card fill, and rgba(255,255,255,0.45) for frames
    const goSvg = `<svg><rect fill="rgba(255,255,255,0.45)"/><rect fill="#ffffff" stroke="#1f2329"/><text fill="#1f2329">Idea</text><line stroke="#787f8a"/></svg>`;
    const adapted = adaptSvgForDarkMode(goSvg, true);
    expect(adapted).toContain('fill="rgba(38,44,58,0.42)"');
    expect(adapted).toContain('fill="#1e273b"');
    expect(adapted).toContain('stroke="#f1f5f9"');
    expect(adapted).toContain('fill="#f1f5f9"');
    expect(adapted).toContain('stroke="#94a3b8"');
    expect(adapted).not.toContain('#1f2329');

    // CJK wrapping breaks long Chinese labels within narrow box width
    const wrapped = wrapSvgText('人工智能知识库架构设计方案', 110, 14);
    expect(wrapped.length).toBeGreaterThanOrEqual(2);
    expect(wrapped.join('')).toBe('人工智能知识库架构设计方案');

    // Connector arrowheads + self-loop geometry
    const loop = buildConnectorPath({ x: 200, y: 180 }, { x: 200, y: 206 }, 'curved');
    expect(loop.d).toContain('C ');
    expect(buildArrowheadPath({ x: 200, y: 206 }, loop.endDir, 2)).toContain('L 200.0 206.0');

    // Mermaid clipboard detection
    expect(isLikelyMermaidSource('sequenceDiagram\n  Alice->>Bob: Hi')).toBe(true);
    expect(isLikelyMermaidSource('```mermaid\nflowchart LR\n  A --> B\n```')).toBe(true);
    expect(isLikelyMermaidSource('Just a plain text note')).toBe(false);

    // Multi-select Align & Distribute
    const mk = (id: string, x: number, y: number, w = 100, h = 50): WhiteboardElement => ({
      id,
      type: 'rect',
      x,
      y,
      width: w,
      height: h,
      strokeColor: 'ink',
      fillColor: 'tint-blue',
      strokeWidth: 2,
      strokeStyle: 'solid',
      opacity: 1,
      zIndex: 0,
    });
    const nodes = [mk('a', 10, 20), mk('b', 80, 100), mk('c', 310, 60)];
    const sel = new Set(['a', 'b', 'c']);
    const alignedTop = alignElements(nodes, sel, 'top');
    expect(alignedTop.map((n) => n.y)).toEqual([20, 20, 20]);

    const distH = distributeElements(nodes, sel, 'horizontal');
    // Span: 10..(310+100=410) = 400, total width = 300, gap = 50 -> x = 10, 160, 310
    expect(distH.map((n) => n.x)).toEqual([10, 160, 310]);
  });

  it('exposes equal four-citizen creation (Note, Canvas, Folder, Collection) across QuickCreateMenu, Sidebar & HomeView', () => {
    const qcm = fs.readFileSync(path.resolve(__dirname, 'components/QuickCreateMenu.tsx'), 'utf8');
    expect(qcm).toContain('grid-cols-2');
    expect(qcm).toContain('data-testid={`quick-create-${item.id}`}');
    expect(qcm).toContain("id: 'note'");
    expect(qcm).toContain("id: 'canvas'");
    expect(qcm).toContain("id: 'folder'");
    expect(qcm).toContain("id: 'collection'");

    const sidebar = fs.readFileSync(path.resolve(__dirname, 'components/Sidebar.tsx'), 'utf8');
    // Sidebar folder hover "+" must open the 4-type creation menu, never hardcode Note-only
    expect(sidebar).not.toContain('New note in folder');
    expect(sidebar).toContain('sidebar-folder-add-');

    const home = fs.readFileSync(path.resolve(__dirname, 'views/HomeView.tsx'), 'utf8');
    expect(home).toContain('home-new-btn');

    const shell = fs.readFileSync(path.resolve(__dirname, 'components/AppShell.tsx'), 'utf8');
    // No duplicate collapsed-only "+" button in AppShell now that HomeView owns "+ New"
    expect(shell).not.toContain('showHomeCollapsedPlus');
  });

  it('uses unified soft .mote-field / .mote-field-pill styling instead of harsh opaque surface-solid input boxes', () => {
    const moteCss = fs.readFileSync(path.resolve(__dirname, 'styles/mote.css'), 'utf8');
    expect(moteCss).toContain('.mote-field');
    expect(moteCss).toContain('.mote-field-pill');

    const srcRoot = path.resolve(__dirname);
    const walk = (dir: string): string[] => {
      const out: string[] = [];
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) out.push(...walk(full));
        else if (entry.name.endsWith('.tsx') && !entry.name.endsWith('.test.tsx')) out.push(full);
      }
      return out;
    };
    for (const file of walk(srcRoot)) {
      const lines = fs.readFileSync(file, 'utf8').split('\n');
      for (let i = 0; i < lines.length; i++) {
        if (/(<input\b|<textarea\b|<select\b)/.test(lines[i])) {
          const chunk = lines.slice(i, i + 16).join(' ');
          const m = chunk.match(/className=(?:"([^"]+)"|\{`([^`]+)`\})/);
          const cls = m ? (m[1] || m[2]) : '';
          expect(cls, `Harsh opaque input box in ${file}:${i + 1}`).not.toContain('bg-[var(--mote-surface-solid)]');
          expect(cls, `Hard solid blue border on input in ${file}:${i + 1}`).not.toMatch(/\bfocus:border-\[var\(--mote-accent\)\](?!\/)/);
        }
      }
    }
  });

  it('defines unified focus-bloom, collapsible, view-in, and exit motion primitives with reduced-motion guards', () => {
    const moteCss = fs.readFileSync(path.resolve(__dirname, 'styles/mote.css'), 'utf8');
    for (const cls of [
      '.mote-field',
      '.mote-glass-input',
      '.mote-focus-card',
      '.mote-focus-underline',
      '.mote-inline-input',
      '.mote-quiet-input',
      '.mote-shortcut-field',
      '.mote-nav-row',
      '.mote-segment-track',
      '.mote-icon-pop',
      '.mote-view-in',
      '.mote-collapse',
      '.mote-scrim-out',
      '.mote-sheet-out',
      '.mote-pop-out',
      '.mote-slide-out-right',
      '.mote-toast-out',
    ]) {
      expect(moteCss, `Missing CSS motion/focus primitive ${cls}`).toContain(cls);
    }
    const reducedSection = moteCss.slice(moteCss.indexOf('@media (prefers-reduced-motion: reduce)'));
    expect(reducedSection).toContain('.mote-view-in');
    expect(reducedSection).toContain('.mote-sheet-out');
    expect(reducedSection).toContain('.mote-shortcut-field');
  });

  it('keeps Sync Folder unlocked on OS lock-screen/suspend while still exiting Hidden Space', () => {
    const mainTs = fs.readFileSync(path.resolve(__dirname, '../electron/main.ts'), 'utf8');
    expect(mainTs).toContain("powerMonitor.on('lock-screen', triggerPrivacyLock)");
    expect(mainTs).toContain("powerMonitor.on('suspend', triggerPrivacyLock)");
    expect(mainTs).toContain("winMgr?.broadcast('mote:window-command', 'privacy-lock')");
    expect(mainTs).not.toContain('/api/v1/sync/lock');
    expect(
      friendlySyncError('manifest.json is missing from paired sync folder (waiting for drive mount or sync)'),
    ).toBe('Sync folder is still waiting for cloud files (manifest.json not synced yet).');
  });
});

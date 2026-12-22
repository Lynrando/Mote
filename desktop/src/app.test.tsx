import React from 'react';
import { act, cleanup, fireEvent, render, waitFor } from '@testing-library/react';
import { EditorContent, useEditor, type Editor } from '@tiptap/react';
import { describe, expect, it, vi } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import ExternalMDView from './views/ExternalMDView';
import { RESUME_ROUTE_STORAGE_KEY, areRoutesEqual, parseMoteDeepLink, readResumedRoute } from './state/useWorkspace';
import {
  clearNotePreviewCache,
  notePreviewCacheMap,
  setNotePreviewCached,
  setWarmGraphCache,
  getWarmGraphCache,
  markWarmGraphStale,
  trimWarmCachesForBackground,
} from './state/viewWarmCaches';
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
import {
  buildMoteEditorExtensions,
  formatLinkPreviewLabel,
  looksLikeMarkdown,
  normalizeEditorLinkHref,
  openEditorLinkHref,
} from './editor/editorCore';
import { LinkInspectorPopover, useEditorLinkInspector } from './editor/EditorPopovers';
import { ToastHost, getToastDurationMs } from './components/ToastHost';
import { extractRawOutgoingRefsFromJSON } from './editor/NoteReferencesFooter';
import { MiniNotePreview } from './components/MiniNotePreview';
import { SegmentedGlassPill } from './components/SegmentedGlassPill';
import {
  adaptSvgForDarkMode,
  alignElements,
  buildArrowheadPath,
  buildConnectorPath,
  distributeElements,
  isLikelyMermaidSource,
  resolveCanvasFill,
  resolveCanvasStroke,
  resolveElementTextColor,
  wrapSvgText,
} from './views/whiteboard/canvasEngine';
import { syncDocumentDark, useDocumentDark } from './hooks/useDocumentDark';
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

    // Perceptual dark-mode adaptation for Mermaid/custom dark strokes & light pastel fills
    expect(resolveCanvasStroke('#111', true)).toBe('#e5e7eb');
    expect(resolveCanvasStroke('#333333', true)).toBe('#e5e7eb');
    expect(resolveCanvasStroke('#0f172a', true)).toBe('#e5e7eb');
    const liftedNavy = resolveCanvasStroke('#1e3a8a', true);
    expect(liftedNavy).not.toBe('#1e3a8a');
    expect(liftedNavy).toMatch(/^#[0-9a-f]{6}$/);

    expect(resolveCanvasFill('#f8fafc', undefined, false, true)).toBe('#23262e');
    expect(resolveCanvasFill('#ececff', undefined, false, true)).toBe('#2c233f');
    expect(resolveCanvasFill('#ffffde', undefined, false, true)).toBe('#382f1e');
    const adaptedCyan = resolveCanvasFill('#e6f7ff', undefined, false, true);
    expect(adaptedCyan).not.toBe('#e6f7ff');
    expect(adaptedCyan).toMatch(/^#[0-9a-f]{6}$/);

    // Text color adapts for high-contrast readability on both dark and bright custom fills
    expect(
      resolveElementTextColor(
        { id: 't1', type: 'rect', x: 0, y: 0, width: 100, height: 50, strokeColor: 'ink', fillColor: 'paper', strokeWidth: 2, strokeStyle: 'solid', opacity: 1, zIndex: 0 },
        true,
      ),
    ).toBe('#f1f5f9');
    expect(
      resolveElementTextColor(
        { id: 't2', type: 'rect', x: 0, y: 0, width: 100, height: 50, strokeColor: 'ink', fillColor: '#facc15', strokeWidth: 2, strokeStyle: 'solid', opacity: 1, zIndex: 0 },
        true,
      ),
    ).toBe('#0a0a0a');

    // adaptSvgForDarkMode also lifts unmapped dark custom strokes & dampens unmapped pastel fills
    const customSvg = `<svg><rect fill="#e6f7ff" stroke="#1e3a8a"/><path stroke="#333"/></svg>`;
    const adaptedCustom = adaptSvgForDarkMode(customSvg, true);
    expect(adaptedCustom).not.toContain('#e6f7ff');
    expect(adaptedCustom).not.toContain('#1e3a8a');
    expect(adaptedCustom).toContain('stroke="#e2e8f0"');

    // useDocumentDark reacts immediately to <html class="dark"> changes
    function ThemeProbe() {
      const dark = useDocumentDark();
      return <span data-testid="doc-dark-probe">{dark ? 'dark' : 'light'}</span>;
    }
    document.documentElement.classList.remove('dark');
    syncDocumentDark();
    const probeView = render(<ThemeProbe />);
    expect(probeView.getByTestId('doc-dark-probe').textContent).toBe('light');
    act(() => {
      document.documentElement.classList.add('dark');
      syncDocumentDark();
    });
    expect(probeView.getByTestId('doc-dark-probe').textContent).toBe('dark');
    act(() => {
      document.documentElement.classList.remove('dark');
      syncDocumentDark();
    });
    expect(probeView.getByTestId('doc-dark-probe').textContent).toBe('light');
    probeView.unmount();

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
      '.mote-doc-in',
      '.mote-doc-switch',
      '.mote-card-interactive::after',
      '[data-mote-topbar-slot] .mote-glass-pill',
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
    expect(reducedSection).toContain('.mote-doc-in');
    expect(reducedSection).toContain('.mote-doc-switch');
    expect(reducedSection).toContain('[data-mote-topbar-slot] .mote-glass-pill');
    expect(reducedSection).toContain('.mote-sheet-out');
    expect(reducedSection).toContain('.mote-shortcut-field');

    // Regression: contentVisibility: 'auto' on .mote-card forces contain: paint and clips card drop-shadows
    const homeCardsSrc = fs.readFileSync(path.resolve(__dirname, 'views/home/HomeCards.tsx'), 'utf8');
    const collectionViewSrc = fs.readFileSync(path.resolve(__dirname, 'views/CollectionView.tsx'), 'utf8');
    expect(homeCardsSrc).not.toContain('contentVisibility');
    expect(collectionViewSrc).not.toContain('contentVisibility');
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

  it('loads external Markdown files under StrictMode without destroyed-editor commands error and renders unified table headers', async () => {
    const moteCss = fs.readFileSync(path.resolve(__dirname, 'styles/mote.css'), 'utf8');
    expect(moteCss).not.toContain('background: #f8f8f8');
    expect(moteCss).toMatch(/\.mote-prose th\s*\{[\s\S]*?background:\s*var\(--mote-surface-subtle\)/);
    expect(moteCss).toContain('border-top-left-radius: 11px');

    const prevDesktop = window.moteDesktop;
    const prevFetch = globalThis.fetch;
    const mockDesktop = {
      getBootstrap: vi.fn(async () => ({ apiBaseUrl: 'http://127.0.0.1:5230', apiToken: 'tok-test' })),
      readExternalFile: vi.fn(async () => ({
        content: '---\ntitle: Spec\n---\n\n| 环境 | 状态 |\n| --- | --- |\n| UAT | 已上线 |\n| Production | 待启用 |\n',
        mtimeMs: 1700000000000,
      })),
      setDocumentEdited: vi.fn(async () => {}),
      onExternalFileChanged: vi.fn(() => () => {}),
      onWindowCommand: vi.fn(() => () => {}),
    };
    Object.defineProperty(window, 'moteDesktop', { value: mockDesktop, configurable: true, writable: true });

    const tableDoc = {
      type: 'doc',
      content: [
        {
          type: 'table',
          content: [
            {
              type: 'tableRow',
              content: [
                { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: '环境' }] }] },
                { type: 'tableHeader', content: [{ type: 'paragraph', content: [{ type: 'text', text: '状态' }] }] },
              ],
            },
            {
              type: 'tableRow',
              content: [
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'UAT' }] }] },
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: '已上线' }] }] },
              ],
            },
            {
              type: 'tableRow',
              content: [
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Production' }] }] },
                { type: 'tableCell', content: [{ type: 'paragraph', content: [{ type: 'text', text: '待启用' }] }] },
              ],
            },
          ],
        },
        {
          type: 'paragraph',
          content: [{ type: 'noteLink', attrs: { targetId: null, label: 'Architecture', rawTarget: 'Architecture', heading: '' } }],
        },
      ],
    };

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/api/v1/markdown/parse')) {
        await new Promise((r) => setTimeout(r, 15));
        return new Response(JSON.stringify({ content_json: tableDoc, plain_text: 'UAT', excerpt: 'UAT' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return new Response(JSON.stringify({ theme_mode: 'light', font_scale: 'medium' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    }) as typeof fetch;

    try {
      const view = render(
        <React.StrictMode>
          <ExternalMDView filePath="/tmp/deploy-spec.md" />
        </React.StrictMode>,
      );

      await waitFor(() => {
        expect(view.container.textContent).toContain('Synced with disk');
      }, { timeout: 3000 });

      expect(view.container.textContent).not.toContain('Cannot read properties of null');
      expect(view.container.textContent).not.toContain('Load error');
      const headers = Array.from(view.container.querySelectorAll('th')).map((el) => el.textContent?.trim());
      expect(headers).toEqual(['环境', '状态']);
      const cells = Array.from(view.container.querySelectorAll('td')).map((el) => el.textContent?.trim());
      expect(cells).toEqual(['UAT', '已上线', 'Production', '待启用']);
      expect(view.container.querySelector('[data-mote-scroll="primary"]')?.className).toContain('mote-stage-veil-prose');
    } finally {
      cleanup();
      globalThis.fetch = prevFetch;
      Object.defineProperty(window, 'moteDesktop', { value: prevDesktop, configurable: true, writable: true });
    }
  });

  it('enforces Scheme A + B memory optimizations: native occlusion, background throttling, idle main-window reclaim, safe route resume, and background cache trim', () => {
    const mainTs = fs.readFileSync(path.resolve(__dirname, '../electron/main.ts'), 'utf8');
    const windowsTs = fs.readFileSync(path.resolve(__dirname, '../electron/windows.ts'), 'utf8');
    const appShellTsx = fs.readFileSync(path.resolve(__dirname, 'components/AppShell.tsx'), 'utf8');
    const codeBlockTsx = fs.readFileSync(path.resolve(__dirname, 'editor/extensions/codeBlock.tsx'), 'utf8');

    // Scheme A: Electron flags + backgroundThrottling + no startup eager 10-chunk preloader + lazy lowlight
    expect(mainTs).toContain("'--max-old-space-size=192'");
    expect(mainTs).toContain("appendSwitch('num-raster-threads', '2')");
    expect(mainTs).not.toContain('CalculateNativeWinOcclusion');
    expect(windowsTs).toContain('backgroundThrottling: true');
    expect(windowsTs).not.toContain('backgroundThrottling: !isPrimary');
    expect(appShellTsx).not.toContain('runWave2');
    expect(codeBlockTsx).toContain('ensureLowlightGrammars');
    expect(codeBlockTsx).not.toContain('createLowlight(common)');

    // Scheme B: Hidden main window 5-min idle reclaim + resume route + deep-link queue
    expect(windowsTs).toContain('MAIN_IDLE_RECLAIM_MS');
    expect(windowsTs).toContain('scheduleMainIdleReclaim');
    expect(windowsTs).toContain('/?resume=1');
    expect(windowsTs).toContain('notifyMainRendererReady');

    // readResumedRoute round-trips valid routes and never restores Hidden Space
    window.localStorage.setItem(RESUME_ROUTE_STORAGE_KEY, JSON.stringify({ kind: 'note', noteId: 'n-42', heading: 'Intro' }));
    expect(readResumedRoute()).toEqual({ kind: 'note', noteId: 'n-42', heading: 'Intro', blockId: undefined });
    window.localStorage.setItem(RESUME_ROUTE_STORAGE_KEY, JSON.stringify({ kind: 'hidden' }));
    expect(readResumedRoute()).toEqual({ kind: 'home' });
    window.localStorage.removeItem(RESUME_ROUTE_STORAGE_KEY);

    // trimWarmCachesForBackground evicts warm caches and bounds notePreviewCacheMap
    clearNotePreviewCache(true);
    setWarmGraphCache({
      apiBase: 'http://127.0.0.1:5230',
      data: { nodes: [], edges: [] },
      fingerprint: 'empty',
      positions: new Map(),
      dim: { w: 100, h: 100 },
    });
    for (let i = 0; i < 50; i++) {
      setNotePreviewCached(`http://127.0.0.1:5230#n-${i}`, { updated_at: i, blocks: [] });
    }
    expect(notePreviewCacheMap.size).toBe(50);
    trimWarmCachesForBackground(12);
    expect(getWarmGraphCache()).toBeNull();
    expect(notePreviewCacheMap.size).toBe(12);
    clearNotePreviewCache(true);
  });

  it('keeps GPU card de-blur, async syntax-highlight splitting, and direct mote-app static IO intact', () => {
    const css = fs.readFileSync(path.resolve(__dirname, 'styles/mote.css'), 'utf8');
    const viteConfig = fs.readFileSync(path.resolve(__dirname, '../vite.config.ts'), 'utf8');
    const codeBlockTsx = fs.readFileSync(path.resolve(__dirname, 'editor/extensions/codeBlock.tsx'), 'utf8');
    const protocolTs = fs.readFileSync(path.resolve(__dirname, '../electron/protocol.ts'), 'utf8');

    const cardRuleMatch = css.match(/\.mote-card\s*\{[^}]*\}/);
    expect(cardRuleMatch).not.toBeNull();
    expect(cardRuleMatch![0]).not.toContain('backdrop-filter');
    expect(css).toMatch(/\.mote-glass-pill\s*\{[^}]*backdrop-filter/);
    expect(css).toMatch(/\.mote-glass-sidebar\s*\{[^}]*backdrop-filter/);

    expect(viteConfig).toContain("return 'syntax-highlight';");
    expect(codeBlockTsx).toContain("import('lowlight')");
    expect(codeBlockTsx).not.toContain("from 'lowlight'");

    expect(protocolTs).toContain('fs.promises.readFile(target)');
    expect(protocolTs).not.toContain('pathToFileURL');
  });

  it('preserves Graph world positions & viewport on stale invalidation and wires UX polish across views', () => {
    const pos = new Map<string, { x: number; y: number }>([['n-1', { x: 42, y: -18 }]]);
    setWarmGraphCache({
      apiBase: 'http://127.0.0.1:5230',
      data: { nodes: [{ id: 'n-1', kind: 'note', label: 'Alpha', degree: 1 }], edges: [] },
      fingerprint: 'n-1:Alpha:1#',
      positions: pos,
      dim: { w: 960, h: 640 },
      viewport: { x: 120, y: -45, zoom: 1.4 },
      stale: false,
    });
    markWarmGraphStale();
    const afterStale = getWarmGraphCache();
    expect(afterStale).not.toBeNull();
    expect(afterStale?.stale).toBe(true);
    expect(afterStale?.positions.get('n-1')).toEqual({ x: 42, y: -18 });
    expect(afterStale?.viewport).toEqual({ x: 120, y: -45, zoom: 1.4 });
    trimWarmCachesForBackground(12);
    expect(getWarmGraphCache()).toBeNull();

    const skillsTsx = fs.readFileSync(path.resolve(__dirname, 'views/SkillsView.tsx'), 'utf8');
    const lintTsx = fs.readFileSync(path.resolve(__dirname, 'components/LintModal.tsx'), 'utf8');
    const richNodesTsx = fs.readFileSync(path.resolve(__dirname, 'editor/extensions/richNodes.tsx'), 'utf8');
    const hiddenTsx = fs.readFileSync(path.resolve(__dirname, 'views/HiddenSpaceView.tsx'), 'utf8');

    expect(skillsTsx).toContain('Auto-sync on edit &amp; workspace sync');
    expect(skillsTsx).toContain("navigate({ kind: 'home', folderId: sk.id }");
    expect(lintTsx).toContain('ids: [findingId]');
    expect(lintTsx).toContain('{ split: true }');
    expect(richNodesTsx).toContain('createPortal(');
    expect(hiddenTsx).toContain("hidden: true");
  });

  it('builds shared editor extensions cleanly and extracts outgoing targetId/noteId references', () => {
    expect(looksLikeMarkdown('# Heading\n- [ ] Task')).toBe(true);
    expect(looksLikeMarkdown('See [[Architecture]] for details')).toBe(true);
    expect(looksLikeMarkdown('plain short text')).toBe(false);

    const inboxNames = buildMoteEditorExtensions({ placeholder: 'Write…' }).map((e) => e.name);
    expect(inboxNames).toContain('placeholder');
    expect(inboxNames).toContain('noteLink');
    expect(inboxNames).not.toContain('moteCollection');
    expect(inboxNames).not.toContain('moteFindReplace');

    const noteNames = buildMoteEditorExtensions({
      includeComments: true,
      includeDocumentEmbeds: true,
      includeFindReplace: true,
    }).map((e) => e.name);
    expect(noteNames).toContain('comment');
    expect(noteNames).toContain('moteCollection');
    expect(noteNames).toContain('moteWhiteboard');
    expect(noteNames).toContain('moteFindReplace');

    const refs = extractRawOutgoingRefsFromJSON({
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [
            { type: 'noteLink', attrs: { targetId: 'note-a', label: 'Spec', heading: 'API' } },
            { type: 'noteLink', attrs: { targetId: 'note-a', label: 'Duplicate' } },
            { type: 'noteLink', attrs: { noteId: 'note-legacy', label: 'Legacy' } },
          ],
        },
        {
          type: 'moteEmbed',
          attrs: { targetId: 'note-embed', target: 'Embedded Note', heading: 'Intro' },
        },
      ],
    });
    expect(refs).toEqual([
      { noteId: 'note-a', fallbackLabel: 'Spec', heading: 'API' },
      { noteId: 'note-legacy', fallbackLabel: 'Legacy', heading: undefined },
      { noteId: 'note-embed', fallbackLabel: 'Embedded Note', heading: 'Intro' },
    ]);
  });

  it('auto-dismisses toasts snappily and pauses countdown while hovered', () => {
    expect(getToastDurationMs({ kind: 'info' })).toBe(1700);
    expect(getToastDurationMs({ kind: 'success' })).toBe(1700);
    expect(getToastDurationMs({ kind: 'undo' })).toBe(3000);
    expect(getToastDurationMs({ kind: 'info', onUndo: () => {} })).toBe(3000);
    expect(getToastDurationMs({ kind: 'error' })).toBe(3400);

    vi.useFakeTimers();
    try {
      const onDismiss = vi.fn();
      const { getByText, rerender } = render(
        <ToastHost toasts={[{ id: 't1', kind: 'info', message: 'Saved' }]} onDismiss={onDismiss} />,
      );

      act(() => {
        vi.advanceTimersByTime(1699);
      });
      expect(onDismiss).not.toHaveBeenCalled();

      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(onDismiss).toHaveBeenCalledWith('t1');

      onDismiss.mockClear();
      rerender(
        <ToastHost
          toasts={[{ id: 't2', kind: 'undo', message: 'Moved memo to Trash', onUndo: () => {} }]}
          onDismiss={onDismiss}
        />,
      );
      const statusEl = getByText('Moved memo to Trash').closest('[role="status"]') as HTMLElement;
      expect(statusEl).not.toBeNull();

      // Advance 1000ms then hover — timer must stay paused indefinitely while hovered
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      fireEvent.mouseEnter(statusEl);
      act(() => {
        vi.advanceTimersByTime(4500);
      });
      expect(onDismiss).not.toHaveBeenCalled();

      // Leaving resumes the remaining ~2000ms countdown
      fireEvent.mouseLeave(statusEl);
      act(() => {
        vi.advanceTimersByTime(1999);
      });
      expect(onDismiss).not.toHaveBeenCalled();
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(onDismiss).toHaveBeenCalledWith('t2');
    } finally {
      cleanup();
      vi.useRealTimers();
    }
  });

  it('deduplicates consecutive identical routes and keeps global Back navigation visible with docked sidebar', () => {
    expect(areRoutesEqual({ kind: 'home' }, { kind: 'home', folderId: null, tag: null })).toBe(true);
    expect(areRoutesEqual({ kind: 'home', folderId: 'f1' }, { kind: 'home', folderId: 'f2' })).toBe(false);
    expect(areRoutesEqual({ kind: 'note', noteId: 'n1' }, { kind: 'note', noteId: 'n1' })).toBe(true);
    expect(areRoutesEqual({ kind: 'note', noteId: 'n1', heading: 'Intro' }, { kind: 'note', noteId: 'n1' })).toBe(false);
    expect(areRoutesEqual({ kind: 'graph', focusId: 'n1' }, { kind: 'graph', focusId: 'n1' })).toBe(true);
    expect(areRoutesEqual({ kind: 'graph', focusId: 'n1' }, { kind: 'graph' })).toBe(false);
    expect(areRoutesEqual({ kind: 'settings', tab: 'sync' }, { kind: 'settings', tab: 'sync' })).toBe(true);
    expect(areRoutesEqual({ kind: 'inbox' }, { kind: 'inbox' })).toBe(true);
    expect(areRoutesEqual({ kind: 'skills' }, { kind: 'hidden' })).toBe(false);

    const appShellSrc = fs.readFileSync(path.resolve(__dirname, 'components/AppShell.tsx'), 'utf8');
    expect(appShellSrc).not.toContain('!dockedSidebar && (canGoBack || canGoForward)');
    expect(appShellSrc).toContain("(canGoBack || canGoForward) && route.kind !== 'settings' && route.kind !== 'hidden'");

    const settingsSrc = fs.readFileSync(path.resolve(__dirname, 'views/SettingsView.tsx'), 'utf8');
    expect(settingsSrc).toContain("if (canGoBack) goBack();");
    expect(settingsSrc).toContain("else navigate({ kind: 'home' });");
  });

  it('previews, opens, edits (text + URL), and unlinks rich links via LinkInspectorPopover', async () => {
    expect(normalizeEditorLinkHref('example.com/path')).toBe('https://example.com/path');
    expect(normalizeEditorLinkHref('mote://note/n1')).toBe('mote://note/n1');
    expect(normalizeEditorLinkHref('mailto:hi@example.com')).toBe('mailto:hi@example.com');
    expect(normalizeEditorLinkHref('javascript:alert(1)')).toBe('');
    expect(normalizeEditorLinkHref('data:text/html,hi')).toBe('');

    expect(formatLinkPreviewLabel('https://www.huggingface.co/spaces/open-llm')).toMatchObject({
      host: 'huggingface.co',
      path: '/spaces/open-llm',
      isDeepLink: false,
      isMail: false,
    });

    const prevDesktop = window.moteDesktop;
    const mockOpenExternalUrl = vi.fn(async () => {});
    const mockOpenDeepLink = vi.fn();
    Object.defineProperty(window, 'moteDesktop', {
      value: { ...(prevDesktop || {}), openExternalUrl: mockOpenExternalUrl },
      configurable: true,
      writable: true,
    });

    expect(openEditorLinkHref('mote://note/abc', { openDeepLink: mockOpenDeepLink })).toBe(true);
    expect(mockOpenDeepLink).toHaveBeenCalledWith('mote://note/abc');

    let exposedEditor: Editor | null = null;
    function LinkHarness() {
      const editor = useEditor({
        immediatelyRender: true,
        extensions: buildMoteEditorExtensions(),
        content: '<p>Read <a href="https://huggingface.co/spaces/open-llm">Open LLM 排行榜近况</a> today</p>',
      });
      exposedEditor = editor;
      const inspector = useEditorLinkInspector({ editor, openDeepLink: mockOpenDeepLink });
      return (
        <div>
          <EditorContent editor={editor} />
          <LinkInspectorPopover controller={inspector} />
        </div>
      );
    }

    try {
      const { getByTestId, getByLabelText, getByRole, queryByTestId } = render(<LinkHarness />);
      await waitFor(() => expect(exposedEditor).not.toBeNull());

      // Place collapsed caret inside the link ("Open LLM 排行榜近况")
      act(() => {
        exposedEditor!.commands.setTextSelection(10);
      });

      const pop = await waitFor(() => getByTestId('editor-link-inspector'));
      expect(pop.textContent).toContain('huggingface.co');
      expect(pop.textContent).toContain('/spaces/open-llm');

      // 1-click Open in browser
      fireEvent.click(getByLabelText('Open link https://huggingface.co/spaces/open-llm'));
      expect(mockOpenExternalUrl).toHaveBeenCalledWith('https://huggingface.co/spaces/open-llm');

      // Inline Edit: update both display text and URL
      fireEvent.click(getByLabelText('Edit link'));
      const textInput = getByLabelText('Link text') as HTMLInputElement;
      const urlInput = getByLabelText('Link URL') as HTMLInputElement;
      expect(textInput.value).toBe('Open LLM 排行榜近况');
      expect(urlInput.value).toBe('https://huggingface.co/spaces/open-llm');

      fireEvent.change(textInput, { target: { value: 'Open LLM Leaderboard' } });
      fireEvent.change(urlInput, { target: { value: 'huggingface.co/open-llm-v2' } });
      fireEvent.click(getByRole('button', { name: 'Save' }));

      await waitFor(() => {
        expect(exposedEditor!.getText()).toBe('Read Open LLM Leaderboard today');
        expect(exposedEditor!.getHTML()).toContain('href="https://huggingface.co/open-llm-v2"');
      });

      // Unlink removes mark while keeping text intact
      fireEvent.click(getByLabelText('Remove link'));
      await waitFor(() => {
        expect(queryByTestId('editor-link-inspector')).toBeNull();
      });
      expect(exposedEditor!.getText()).toBe('Read Open LLM Leaderboard today');
      expect(exposedEditor!.getHTML()).not.toContain('<a ');
    } finally {
      cleanup();
      Object.defineProperty(window, 'moteDesktop', { value: prevDesktop, configurable: true, writable: true });
    }
  });

  it('constrains .mote-collapse grid column width so long sidebar titles truncate cleanly instead of hard-clipping', () => {
    const moteCss = fs.readFileSync(path.resolve(__dirname, 'styles/mote.css'), 'utf8');
    const collapseBlock = moteCss.slice(moteCss.indexOf('.mote-collapse {'), moteCss.indexOf('@media (prefers-reduced-motion: reduce)'));
    expect(collapseBlock).toContain('grid-template-columns: minmax(0, 1fr)');
    expect(collapseBlock).toContain('min-width: 0');
    expect(moteCss).toContain('.mote-sidebar-feather-sm');
    expect(moteCss).toContain('.mote-sidebar-feather-wide');

    const sidebarSrc = fs.readFileSync(path.resolve(__dirname, 'components/Sidebar.tsx'), 'utf8');
    expect(sidebarSrc).toContain('overflow-x-hidden');
    expect(sidebarSrc).toContain('setTitleIfTruncated');
  });

  it('respects Page Width (global and per-note) inside PinnedNoteShell while keeping Side-Peek compact width unchanged', async () => {
    const mainSrc = fs.readFileSync(path.resolve(__dirname, 'main.tsx'), 'utf8');
    expect(mainSrc).toContain('<NoteEditor noteId={noteId} compact respectPageWidth onStatusChange={setStatus} />');

    const noteEditorSrc = fs.readFileSync(path.resolve(__dirname, 'editor/NoteEditor.tsx'), 'utf8');
    expect(noteEditorSrc).toContain('const applyPageWidth = respectPageWidth ?? !compact;');

    const { default: NoteEditor } = await import('./editor/NoteEditor');
    const { WorkspaceProvider } = await import('./state/useWorkspace');

    let currentPrefs: Record<string, unknown> = {
      page_width: 'standard',
      note_page_widths: {},
    };
    const origFetch = globalThis.fetch;
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/api/v1/ui-prefs')) {
        return new Response(JSON.stringify(currentPrefs), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (url.includes('/api/v1/workspace')) {
        return new Response(
          JSON.stringify({
            folders: [],
            notes: [{ id: 'n-pin', title: 'Pinned Note', folder_id: null, pinned: false, tags: [], created_at: 1, updated_at: 1 }],
            databases: [],
            whiteboards: [],
            deleted_whiteboards: [],
            property_values: [],
            comment_counts: {},
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/notes/n-pin')) {
        return new Response(
          JSON.stringify({
            id: 'n-pin',
            title: 'Pinned Note',
            content_json: { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello pinned' }] }] },
            tags: [],
            created_at: 1,
            updated_at: 1,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }) as typeof fetch;

    try {
      // 1. Pinned note with global page_width='standard' -> max-w-[740px]
      const r1 = render(
        <WorkspaceProvider apiBaseUrl="http://127.0.0.1:15230">
          <NoteEditor noteId="n-pin" compact respectPageWidth />
        </WorkspaceProvider>,
      );
      await waitFor(() => {
        const stage = r1.container.querySelector('[data-page-width]');
        expect(stage?.getAttribute('data-page-width')).toBe('standard');
        expect(stage?.className).toContain('max-w-[740px]');
      });
      cleanup();

      // 2. Pinned note with per-note override 'wide' -> max-w-[960px]
      currentPrefs = { page_width: 'standard', note_page_widths: { 'n-pin': 'wide' } };
      const r2 = render(
        <WorkspaceProvider apiBaseUrl="http://127.0.0.1:15230">
          <NoteEditor noteId="n-pin" compact respectPageWidth />
        </WorkspaceProvider>,
      );
      await waitFor(() => {
        const stage = r2.container.querySelector('[data-page-width]');
        expect(stage?.getAttribute('data-page-width')).toBe('wide');
        expect(stage?.className).toContain('max-w-[960px]');
      });
      cleanup();

      // 3. Pinned note with per-note override 'full' -> max-w-none
      currentPrefs = { page_width: 'standard', note_page_widths: { 'n-pin': 'full' } };
      const r3 = render(
        <WorkspaceProvider apiBaseUrl="http://127.0.0.1:15230">
          <NoteEditor noteId="n-pin" compact respectPageWidth />
        </WorkspaceProvider>,
      );
      await waitFor(() => {
        const stage = r3.container.querySelector('[data-page-width]');
        expect(stage?.getAttribute('data-page-width')).toBe('full');
        expect(stage?.className).toContain('max-w-none');
      });
      cleanup();

      // 4. Compact without respectPageWidth (Collection Side-Peek) stays max-w-none
      currentPrefs = { page_width: 'standard', note_page_widths: {} };
      const r4 = render(
        <WorkspaceProvider apiBaseUrl="http://127.0.0.1:15230">
          <NoteEditor noteId="n-pin" compact />
        </WorkspaceProvider>,
      );
      await waitFor(() => {
        const stage = r4.container.querySelector('[data-page-width]');
        expect(stage?.getAttribute('data-page-width')).toBe('compact');
        expect(stage?.className).toContain('max-w-none');
      });
    } finally {
      cleanup();
      globalThis.fetch = origFetch;
    }
  });
});

import React from 'react';
import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import { parseMoteDeepLink } from './state/useWorkspace';
import { computeLineDiff, folderToneForID, formatHumanDate, resolveTemplateTitle, tagColorClass, unwrapPropValue } from './utils/format';
import { formatAcceleratorTokens, friendlySyncError } from './utils/shortcuts';
import { OPTION_COLOR_CLASSES, parseVisiblePropsConfig, resolveOptionColorClass, resolveOptionDotClass } from './views/collections/collectionQuery';
import { MoteApiClient } from './api/client';
import { MiniNotePreview } from './components/MiniNotePreview';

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
});

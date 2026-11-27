import { afterEach, describe, expect, it, vi } from 'vitest';
import { MoteApiClient } from './client';
import { ResolveFolderTree, orderAtEnd, orderBetween } from '../core';

afterEach(() => {
  vi.restoreAllMocks();
});

describe('MoteApiClient & Core Helpers', () => {
  it('normalizes workspace notes, pinned bool/int, content_json object/string, and tag shapes', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/api/v1/workspace')) {
        return new Response(
          JSON.stringify({
            folders: [{ id: 'f1', parent_id: null, name: 'Work', icon: '', sort_order: 'a0', created_at: 1, updated_at: 1, deleted_at: null }],
            databases: [],
            property_definitions: [],
            views: [],
            notes: [
              {
                id: 'n1',
                folder_id: 'f1',
                database_id: null,
                title: 'Hello',
                excerpt: 'World',
                cover_blob_hash: '',
                pinned: 1,
                tags: [{ id: 't1', label: 'focus' }],
                created_at: 100,
                updated_at: 200,
                deleted_at: null,
              },
            ],
            property_values: [],
            tags: [{ id: 't1', label: 'focus', count: 1 }],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/notes/n1')) {
        return new Response(
          JSON.stringify({
            id: 'n1',
            folder_id: 'f1',
            database_id: null,
            title: 'Hello',
            excerpt: 'World',
            plain_text: 'World',
            content_json: JSON.stringify({ type: 'doc', content: [{ type: 'paragraph' }] }),
            cover_blob_hash: '',
            pinned: true,
            tags: ['focus'],
            created_at: 100,
            updated_at: 200,
            deleted_at: null,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 200 });
    });

    const client = new MoteApiClient('http://127.0.0.1:5230');
    const ws = await client.getWorkspace();
    expect(ws.notes).toHaveLength(1);
    expect(ws.notes[0]?.pinned).toBe(true);
    expect(ws.notes[0]?.tags).toEqual(['focus']);
    expect(ws.templates).toEqual([]);
    expect(ws.backlink_counts).toEqual({});

    const detail = await client.getNote('n1');
    expect(detail.content_json?.type).toBe('doc');
    expect(detail.backlinks).toEqual([]);
    expect(detail.outlinks).toEqual([]);
    expect(client.getBlobUrl('abc', { thumb: 'w400' })).toBe(
      'http://127.0.0.1:5230/api/v1/blobs/abc?thumb=w400',
    );
    expect(client.exportZipUrl(true)).toBe('http://127.0.0.1:5230/api/v1/export/zip?include_trash=true');
    expect(fetchSpy).toHaveBeenCalledTimes(2);
  });

  it('fetches and normalizes getBacklinks, getNote backlinks/outlinks, and workspace backlink_counts', async () => {
    const sampleBacklink = {
      note_id: 'note-src',
      title: '架构评审',
      excerpt: '核心结论摘要',
      folder_id: 'folder-eng',
      folder_path: '研发/架构',
      heading: '存储层',
      context: '详见 [[存储引擎#存储层]] 中的事务设计。',
      updated_at: 1700000100000,
    };
    const sampleOutlink = {
      note_id: 'note-ref',
      title: '索引协议',
      folder_id: '',
      folder_path: '',
      heading: '',
      exists: true,
    };

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url =
        typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/api/v1/workspace')) {
        return new Response(
          JSON.stringify({
            folders: [],
            databases: [],
            property_definitions: [],
            views: [],
            notes: [],
            property_values: [],
            tags: [],
            backlink_counts: { 'note-target': 2 },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/notes/note-target')) {
        return new Response(
          JSON.stringify({
            id: 'note-target',
            folder_id: null,
            database_id: null,
            title: '存储引擎',
            excerpt: 'WAL 日志与索引',
            plain_text: 'WAL 日志与索引',
            content_json: { type: 'doc', content: [{ type: 'paragraph' }] },
            cover_blob_hash: '',
            pinned: false,
            tags: [],
            created_at: 100,
            updated_at: 200,
            deleted_at: null,
            backlinks: [sampleBacklink],
            outlinks: [sampleOutlink],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/notes/note-target/backlinks')) {
        return new Response(
          JSON.stringify({
            backlinks: [sampleBacklink],
            outlinks: [sampleOutlink],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 200 });
    });

    const client = new MoteApiClient('http://127.0.0.1:5230');

    const ws = await client.getWorkspace();
    expect(ws.backlink_counts).toEqual({ 'note-target': 2 });

    const note = await client.getNote('note-target');
    expect(note.backlinks).toEqual([sampleBacklink]);
    expect(note.outlinks).toEqual([{ ...sampleOutlink, folder_id: null }]);

    const res = await client.getBacklinks('note-target');
    expect(res.backlinks).toEqual([sampleBacklink]);
    expect(res.outlinks).toEqual([{ ...sampleOutlink, folder_id: null }]);
    expect(fetchSpy).toHaveBeenCalledWith(
      'http://127.0.0.1:5230/api/v1/notes/note-target/backlinks',
      expect.anything(),
    );
  });

  it('orders lexicographic keys strictly and resolves folder trees with cycle detachment', () => {
    const first = orderAtEnd([]);
    const second = orderAtEnd([first]);
    const mid = orderBetween(first, second);
    expect(first < mid).toBe(true);
    expect(mid < second).toBe(true);

    const tree = ResolveFolderTree([
      { id: 'a', parent_id: 'b', sort_order: 'a0', updated_at: 10, deleted_at: null },
      { id: 'b', parent_id: 'a', sort_order: 'a1', updated_at: 20, deleted_at: null },
      { id: 'c', parent_id: 'd', sort_order: 'a2', updated_at: 30, deleted_at: null },
      { id: 'd', parent_id: 'b', sort_order: 'a3', updated_at: 40, deleted_at: 50 },
    ]);
    expect(tree.detachedCycles).toEqual(['a']);
    // Soft-deleted folder d falls back transparently to nearest live ancestor b
    expect(tree.effectiveParentMap.get('c')).toBe('b');
    expect(tree.resolveNoteFolder({ folder_id: 'd', database_id: null })).toBe('b');
  });

  it('supports template CRUD, saveNoteAsTemplate, workspace templates, and instantiateTemplate APIs', async () => {
    const calls: Array<{ method: string; url: string; body?: unknown }> = [];
    const sampleTpl = {
      id: 'tpl-1',
      name: '会议纪要',
      icon: '📝',
      description: '标准会议记录',
      scope: 'any',
      title_pattern: '{{date}} 会议纪要',
      content_json: {
        type: 'doc',
        content: [{ type: 'paragraph', content: [{ type: 'text', text: '议程' }] }],
      },
      tags: ['会议'],
      properties: {
        p1: { value_type: 'select', value_json: '{"t":"select","v":"opt1"}' },
      },
      sort_order: 'a0',
      created_at: 100,
      updated_at: 200,
      deleted_at: null,
    };

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url =
        typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const method = init?.method ?? 'GET';
      const body =
        typeof init?.body === 'string' && init.body ? (JSON.parse(init.body) as unknown) : undefined;
      calls.push({ method, url, body });

      if (url.endsWith('/api/v1/workspace')) {
        return new Response(
          JSON.stringify({
            folders: [],
            databases: [],
            property_definitions: [],
            views: [],
            notes: [],
            property_values: [],
            tags: [],
            templates: [sampleTpl],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/templates?scope=database')) {
        return new Response(JSON.stringify({ templates: [sampleTpl] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/api/v1/templates/tpl-1') && method === 'GET') {
        return new Response(JSON.stringify(sampleTpl), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url.endsWith('/api/v1/templates') && method === 'POST') {
        return new Response(
          JSON.stringify({ ...sampleTpl, ...(body as Record<string, unknown>), id: 'tpl-2' }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/templates/tpl-1') && method === 'PATCH') {
        return new Response(
          JSON.stringify({ ...sampleTpl, ...(body as Record<string, unknown>) }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/templates/tpl-1/instantiate') && method === 'POST') {
        return new Response(
          JSON.stringify({
            id: 'note-from-tpl',
            folder_id: null,
            database_id: 'sys_default_db',
            title: '2026-11-27 会议纪要',
            excerpt: '议程',
            plain_text: '议程',
            content_json: sampleTpl.content_json,
            cover_blob_hash: '',
            pinned: false,
            tags: ['会议'],
            created_at: 300,
            updated_at: 300,
            deleted_at: null,
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/templates/tpl-1') && method === 'DELETE') {
        return new Response(null, { status: 204 });
      }
      return new Response('{}', { status: 200 });
    });

    const client = new MoteApiClient('http://127.0.0.1:5230');

    const ws = await client.getWorkspace();
    expect(ws.templates).toHaveLength(1);
    expect(ws.templates?.[0]?.name).toBe('会议纪要');
    expect(ws.templates?.[0]?.properties.p1?.value_type).toBe('select');

    const dbList = await client.listTemplates('database');
    expect(dbList).toHaveLength(1);

    const fetched = await client.getTemplate('tpl-1');
    expect(fetched.title_pattern).toBe('{{date}} 会议纪要');

    const created = await client.createTemplate({ name: '读书笔记', icon: '📚', scope: 'note' });
    expect(created.id).toBe('tpl-2');
    expect(created.scope).toBe('note');

    const savedFromNote = await client.saveNoteAsTemplate({
      from_note_id: 'n1',
      name: '复盘模板',
      icon: '🎯',
      scope: 'any',
    });
    expect(savedFromNote.name).toBe('复盘模板');
    expect(calls[calls.length - 1]?.body).toEqual({
      from_note_id: 'n1',
      name: '复盘模板',
      icon: '🎯',
      scope: 'any',
    });

    const patched = await client.updateTemplate('tpl-1', {
      name: '周会纪要',
      title_pattern: '{{date}} {{weekday}} 周会',
    });
    expect(patched.name).toBe('周会纪要');

    const instantiated = await client.instantiateTemplate('tpl-1', {
      target: 'database',
      extra_tags: ['重要'],
      extra_properties: {
        p2: { value_type: 'text', value_json: '{"t":"text","v":"Q4"}' },
      },
    });
    expect(instantiated.id).toBe('note-from-tpl');
    expect(instantiated.database_id).toBe('sys_default_db');

    await client.deleteTemplate('tpl-1');
    expect(calls.some((c) => c.method === 'DELETE' && c.url.endsWith('/api/v1/templates/tpl-1'))).toBe(
      true,
    );
  });

  it('supports Phase 1 headings, revisions, import (markdown & zip), fetchExternalImage, and desktop settings APIs', async () => {
    const calls: Array<{ method: string; url: string; body?: unknown }> = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url =
        typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const method = init?.method ?? 'GET';
      const body =
        typeof init?.body === 'string' && init.body
          ? (JSON.parse(init.body) as unknown)
          : init?.body;
      calls.push({ method, url, body });

      if (url.endsWith('/api/v1/notes/n1/headings')) {
        return new Response(
          JSON.stringify({
            headings: [
              { text: '架构概览', level: 1, kind: 'heading' },
              { text: '折叠详情', level: 2, kind: 'toggleHeading' },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/notes/n1/revisions') && method === 'GET') {
        return new Response(
          JSON.stringify({
            revisions: [
              {
                id: 'rev-1',
                note_id: 'n1',
                title: '旧标题',
                excerpt: '旧摘要',
                plain_text: '旧正文第一行\n旧正文第二行',
                reason: 'auto',
                created_at: 1700000000000,
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/notes/n1/revisions/rev-1') && method === 'GET') {
        return new Response(
          JSON.stringify({
            id: 'rev-1',
            note_id: 'n1',
            title: '旧标题',
            excerpt: '旧摘要',
            plain_text: '旧正文第一行\n旧正文第二行',
            content_json: {
              type: 'doc',
              content: [{ type: 'paragraph', content: [{ type: 'text', text: '旧正文第一行' }] }],
            },
            reason: 'auto',
            created_at: 1700000000000,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/notes/n1/revisions/rev-1/restore') && method === 'POST') {
        return new Response(
          JSON.stringify({
            id: 'n1',
            folder_id: null,
            database_id: null,
            title: '旧标题',
            excerpt: '旧摘要',
            plain_text: '旧正文第一行\n旧正文第二行',
            content_json: {
              type: 'doc',
              content: [{ type: 'paragraph', content: [{ type: 'text', text: '旧正文第一行' }] }],
            },
            cover_blob_hash: '',
            pinned: false,
            tags: [],
            created_at: 100,
            updated_at: 300,
            deleted_at: null,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/import/markdown') && method === 'POST') {
        return new Response(
          JSON.stringify({
            folders_created: 1,
            notes_created: 2,
            blobs_created: 0,
            links_resolved: 1,
            note_ids: ['n-imp-1', 'n-imp-2'],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/import/zip') && method === 'POST') {
        return new Response(
          JSON.stringify({
            folders_created: 2,
            notes_created: 5,
            blobs_created: 3,
            links_resolved: 4,
            note_ids: ['n-z-1'],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/blobs/fetch-url') && method === 'POST') {
        return new Response(
          JSON.stringify({
            sha256: 'f'.repeat(64),
            url: `/api/v1/blobs/${'f'.repeat(64)}`,
            mime_type: 'image/webp',
            size_bytes: 2048,
            width: 800,
            height: 600,
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/desktop/settings') && method === 'GET') {
        return new Response(
          JSON.stringify({
            quicknote_hotkey: 'Alt+Space',
            hide_on_close: true,
            auto_localize_images: true,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/desktop/settings') && method === 'PATCH') {
        return new Response(
          JSON.stringify({
            quicknote_hotkey: 'Cmd+Shift+N',
            hide_on_close: false,
            auto_localize_images: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 200 });
    });

    const client = new MoteApiClient('http://127.0.0.1:5230');

    const headings = await client.getNoteHeadings('n1');
    expect(headings).toEqual([
      { text: '架构概览', level: 1, kind: 'heading' },
      { text: '折叠详情', level: 2, kind: 'toggleHeading' },
    ]);

    const revs = await client.listNoteRevisions('n1');
    expect(revs).toHaveLength(1);
    expect(revs[0]?.reason).toBe('auto');

    const revDetail = await client.getNoteRevision('n1', 'rev-1');
    expect(revDetail.content_json?.type).toBe('doc');

    const restored = await client.restoreNoteRevision('n1', 'rev-1');
    expect(restored.title).toBe('旧标题');

    const mdImport = await client.importMarkdown({
      files: [{ path: 'docs/a.md', content: '# A\n[[B]]' }],
      folder_id: 'f-root',
    });
    expect(mdImport).toEqual({
      folders_created: 1,
      notes_created: 2,
      blobs_created: 0,
      links_resolved: 1,
      note_ids: ['n-imp-1', 'n-imp-2'],
    });

    const zipBlob = new File([new Uint8Array([80, 75, 5, 6])], 'vault.zip', {
      type: 'application/zip',
    });
    const zipImport = await client.importZip(zipBlob, 'f-root');
    expect(zipImport.blobs_created).toBe(3);
    const zipCall = calls.find((c) => c.url.endsWith('/api/v1/import/zip'));
    expect(zipCall?.body).toBeInstanceOf(FormData);
    expect((zipCall?.body as FormData).get('folder_id')).toBe('f-root');

    const fetchedImg = await client.fetchExternalImage('https://example.com/pic.webp');
    expect(fetchedImg).toEqual({
      sha256: 'f'.repeat(64),
      objectUrl: `http://127.0.0.1:5230/api/v1/blobs/${'f'.repeat(64)}`,
      mimeType: 'image/webp',
      sizeBytes: 2048,
      width: 800,
      height: 600,
    });

    const desktopCfg = await client.getDesktopSettings();
    expect(desktopCfg.quicknote_hotkey).toBe('Alt+Space');
    expect(desktopCfg.auto_localize_images).toBe(true);

    const patchedCfg = await client.patchDesktopSettings({
      quicknote_hotkey: 'Cmd+Shift+N',
      hide_on_close: false,
      auto_localize_images: false,
    });
    expect(patchedCfg).toEqual({
      quicknote_hotkey: 'Cmd+Shift+N',
      hide_on_close: false,
      auto_localize_images: false,
    });
  });

  it('handles full whiteboard REST API CRUD, workspace summary normalization, and soft-delete restore', async () => {
    const calls: Array<{ url: string; method: string; body?: string }> = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url =
        typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      const method = init?.method ?? 'GET';
      calls.push({ url, method, body: typeof init?.body === 'string' ? init.body : undefined });

      if (url.endsWith('/api/v1/workspace')) {
        return new Response(
          JSON.stringify({
            folders: [],
            databases: [],
            property_definitions: [],
            views: [],
            notes: [],
            property_values: [],
            tags: [],
            whiteboards: [
              {
                id: 'wb-1',
                folder_id: '',
                title: '架构草图',
                thumbnail_svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>',
                pinned: 1,
                is_embedded: 0,
                element_count: 3,
                created_at: 100,
                updated_at: 200,
                deleted_at: null,
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/whiteboards?') && method === 'GET') {
        return new Response(
          JSON.stringify({
            whiteboards: [
              {
                id: 'wb-del',
                folder_id: null,
                title: '已删除白板',
                thumbnail_svg: '',
                pinned: false,
                is_embedded: false,
                element_count: 1,
                created_at: 100,
                updated_at: 150,
                deleted_at: 300,
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/whiteboards') && method === 'POST') {
        return new Response(
          JSON.stringify({
            id: 'wb-new',
            folder_id: 'f-1',
            title: '产品规划',
            scene_json: JSON.stringify({
              version: 1,
              viewport: { x: 0, y: 0, zoom: 1 },
              elements: [],
            }),
            thumbnail_svg: '',
            pinned: false,
            is_embedded: false,
            element_count: 0,
            created_at: 100,
            updated_at: 100,
            deleted_at: null,
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/whiteboards/wb-new') && method === 'GET') {
        return new Response(
          JSON.stringify({
            id: 'wb-new',
            folder_id: 'f-1',
            title: '产品规划',
            scene_json: { version: 1, viewport: { x: 10, y: 20, zoom: 1 }, elements: [{ id: 'e1' }] },
            thumbnail_svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>',
            pinned: true,
            is_embedded: false,
            element_count: 1,
            created_at: 100,
            updated_at: 200,
            deleted_at: null,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/whiteboards/wb-new') && method === 'PATCH') {
        return new Response(
          JSON.stringify({
            id: 'wb-new',
            folder_id: null,
            title: '产品规划 v2',
            scene_json: { version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] },
            thumbnail_svg: '',
            pinned: true,
            is_embedded: false,
            element_count: 0,
            created_at: 100,
            updated_at: 250,
            deleted_at: null,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/whiteboards/wb-new/restore') && method === 'POST') {
        return new Response(
          JSON.stringify({
            id: 'wb-new',
            folder_id: null,
            title: '产品规划 v2',
            scene_json: { version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] },
            thumbnail_svg: '',
            pinned: true,
            is_embedded: false,
            element_count: 0,
            created_at: 100,
            updated_at: 260,
            deleted_at: null,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.includes('/api/v1/whiteboards/wb-new') && method === 'DELETE') {
        return new Response(
          JSON.stringify({
            id: 'wb-new',
            folder_id: null,
            title: '产品规划 v2',
            scene_json: { version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] },
            thumbnail_svg: '',
            pinned: true,
            is_embedded: false,
            element_count: 0,
            created_at: 100,
            updated_at: 255,
            deleted_at: 255,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 200 });
    });

    const client = new MoteApiClient('http://127.0.0.1:5230');
    const ws = await client.getWorkspace();
    expect(ws.whiteboards).toHaveLength(1);
    expect(ws.whiteboards?.[0]?.pinned).toBe(true);
    expect(ws.whiteboards?.[0]?.folder_id).toBeNull();

    const listed = await client.listWhiteboards({ includeDeleted: true, includeEmbedded: true });
    expect(listed).toHaveLength(1);
    expect(listed[0]?.deleted_at).toBe(300);
    expect(
      calls.some((c) => c.url.includes('include_deleted=true') && c.url.includes('include_embedded=true')),
    ).toBe(true);

    const created = await client.createWhiteboard({ title: '产品规划', folder_id: 'f-1' });
    expect(created.id).toBe('wb-new');
    expect(created.scene_json.version).toBe(1);

    const fetched = await client.getWhiteboard('wb-new');
    expect(fetched.element_count).toBe(1);

    const patched = await client.patchWhiteboard('wb-new', { title: '产品规划 v2', folder_id: null });
    expect(patched.title).toBe('产品规划 v2');
    expect(patched.folder_id).toBeNull();
    const patchCall = calls.find((c) => c.method === 'PATCH');
    expect(JSON.parse(patchCall?.body ?? '{}')).toEqual({ title: '产品规划 v2', folder_id: null });

    const deleted = await client.deleteWhiteboard('wb-new');
    expect(deleted?.deleted_at).toBe(255);

    const restored = await client.restoreWhiteboard('wb-new');
    expect(restored.deleted_at).toBeNull();

    await client.deleteWhiteboard('wb-new', true);
    expect(calls.some((c) => c.method === 'DELETE' && c.url.endsWith('?permanent=true'))).toBe(true);
  });

  it('normalizes attached_note_ids on WhiteboardSummary and extracts fallback noteCard IDs from WhiteboardRecord scene_json', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.endsWith('/api/v1/workspace')) {
        return new Response(
          JSON.stringify({
            folders: [],
            databases: [],
            property_definitions: [],
            views: [],
            notes: [],
            property_values: [],
            tags: [],
            whiteboards: [
              {
                id: 'wb-1',
                folder_id: null,
                title: '架构图',
                thumbnail_svg: '',
                pinned: false,
                is_embedded: false,
                element_count: 2,
                attached_note_ids: ['n-1', 'n-2', 'n-1', ''],
                created_at: 100,
                updated_at: 200,
                deleted_at: null,
              },
              {
                id: 'wb-2',
                folder_id: null,
                title: '空板',
                thumbnail_svg: '',
                pinned: false,
                is_embedded: false,
                element_count: 0,
                created_at: 100,
                updated_at: 200,
                deleted_at: null,
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/whiteboards/wb-fallback')) {
        return new Response(
          JSON.stringify({
            id: 'wb-fallback',
            folder_id: null,
            title: '旧记录',
            thumbnail_svg: '',
            pinned: false,
            is_embedded: false,
            element_count: 2,
            scene_json: {
              version: 1,
              viewport: { x: 0, y: 0, zoom: 1 },
              elements: [
                { id: 'c1', type: 'noteCard', noteId: 'note-a' },
                { id: 'c2', type: 'rect' },
                { id: 'c3', type: 'noteCard', noteId: 'note-b' },
                { id: 'c4', type: 'noteCard', noteId: 'note-a' },
              ],
            },
            created_at: 100,
            updated_at: 200,
            deleted_at: null,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('{}', { status: 200 });
    });

    const client = new MoteApiClient('http://127.0.0.1:5230');
    const ws = await client.getWorkspace();
    expect(ws.whiteboards?.[0]?.attached_note_ids).toEqual(['n-1', 'n-2']);
    expect(ws.whiteboards?.[1]?.attached_note_ids).toEqual([]);

    const rec = await client.getWhiteboard('wb-fallback');
    expect(rec.attached_note_ids).toEqual(['note-a', 'note-b']);
  });
});

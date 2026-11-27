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
});

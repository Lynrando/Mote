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

    const detail = await client.getNote('n1');
    expect(detail.content_json?.type).toBe('doc');
    expect(client.getBlobUrl('abc', { thumb: 'w400' })).toBe(
      'http://127.0.0.1:5230/api/v1/blobs/abc?thumb=w400',
    );
    expect(client.exportZipUrl(true)).toBe('http://127.0.0.1:5230/api/v1/export/zip?include_trash=true');
    expect(fetchSpy).toHaveBeenCalledTimes(2);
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
});

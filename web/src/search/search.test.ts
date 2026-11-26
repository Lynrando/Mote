import { describe, expect, it } from 'vitest';
import type { NoteRecord } from '../db/types';
import { TwoTierSearchEngine, tokenizeText } from './index';

function makeNote(partial: Partial<NoteRecord> & { id: string; title: string }): NoteRecord {
  return {
    folder_id: null,
    database_id: null,
    placement_hlc: '1764201600000-0000-00000001',
    plain_text: '',
    excerpt: '',
    cover_blob_hash: '',
    pinned: 0,
    created_at: 1764201600000,
    updated_hlc: '1764201600000-0000-00000001',
    title_hlc: '1764201600000-0000-00000001',
    pinned_hlc: '1764201600000-0000-00000001',
    projection_hlc: '1764201600000-0000-00000001',
    deleted_at: null,
    deleted_hlc: null,
    revived_hlc: null,
    last_crdt_seq: 0,
    ...partial,
  };
}

describe('search/TwoTierSearchEngine (CJK + Latin)', () => {
  it('tokenizes Chinese and mixed Latin text via Intl.Segmenter', () => {
    const tokens = tokenizeText('本地优先笔记架构设计 Local-first Yjs');
    expect(tokens).toContain('local');
    expect(tokens).toContain('yjs');
    expect(tokens.some((t) => t.includes('本地') || t.includes('架构'))).toBe(true);
  });

  it('finds matches across hot tier (title+excerpt) and full-text tier (deep plain_text) with highlighted snippets', async () => {
    const engine = new TwoTierSearchEngine({ chunkSize: 1 });
    const notes: NoteRecord[] = [
      makeNote({
        id: 'n1',
        title: '本地优先笔记架构设计',
        excerpt: '探讨 Dexie 与 Yjs 同步协议的核心权衡',
        plain_text: '探讨 Dexie 与 Yjs 同步协议的核心权衡。离线状态下仍然保持零延迟写作与毫秒级目录检索。',
      }),
      makeNote({
        id: 'n2',
        title: '周末采购清单',
        excerpt: '牛奶、咖啡豆、苹果',
        plain_text:
          '牛奶、咖啡豆、苹果。顺便记得买一根雷电四数据线用于外接便携显示器调试移动端PWA体验。',
      }),
      makeNote({
        id: 'n3',
        title: '已删除的架构笔记',
        excerpt: '不应被搜到',
        plain_text: '本地优先架构',
        deleted_at: 1764201700000,
      }),
    ];

    await engine.indexNotes(notes);
    expect(engine.isFullTextReady()).toBe(true);

    // Hot title match + deleted exclusion
    const archHits = engine.search('架构');
    expect(archHits.map((h) => h.noteId)).toEqual(['n1']);
    expect(archHits[0]!.titleHighlights.length).toBeGreaterThan(0);
    const hl = archHits[0]!.titleHighlights[0]!;
    expect(archHits[0]!.title.slice(hl.start, hl.end)).toBe('架构');

    // Deep full-text body match (not present in title or excerpt!)
    const deepHits = engine.search('便携显示器');
    expect(deepHits.map((h) => h.noteId)).toEqual(['n2']);
    expect(deepHits[0]!.source).toBe('fulltext');
    expect(deepHits[0]!.snippet).toContain('便携显示器');
    expect(deepHits[0]!.snippetHighlights.length).toBeGreaterThan(0);

    // Incremental upsert & soft-delete removal
    engine.upsertNote({ ...notes[0]!, deleted_at: Date.now() });
    expect(engine.search('架构')).toEqual([]);
  });
});

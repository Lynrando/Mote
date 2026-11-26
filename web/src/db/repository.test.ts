import { afterEach, describe, expect, it } from 'vitest';
import { SYS_DEFAULT_DATABASE_ID, SYS_PROP_TAGS_ID, tagOptionId } from '../core/constants';
import {
  MoteRepository,
  coercePropertyValue,
  createMoteDB,
  mergeFolderRecord,
  mergeMultiSelectMaps,
  mergeNoteRecord,
  type MoteDB,
} from './index';

let dbCounter = 0;
const openDbs: MoteDB[] = [];

function createTestRepo(nowFn?: () => number): { db: MoteDB; repo: MoteRepository } {
  const db = createMoteDB(`mote_repo_test_${Date.now()}_${++dbCounter}`);
  openDbs.push(db);
  return { db, repo: new MoteRepository(db, nowFn) };
}

afterEach(async () => {
  while (openDbs.length > 0) {
    const db = openDbs.pop()!;
    db.close();
    await db.delete();
  }
});

describe('db/repository & merge invariants', () => {
  it('auto-initializes built-in global Tags property and defaults new notes to Inbox', async () => {
    const { db, repo } = createTestRepo();
    await repo.init();

    const tagsDef = await db.property_definitions.get(SYS_PROP_TAGS_ID);
    expect(tagsDef).toBeDefined();
    expect(tagsDef?.database_id).toBeNull();
    expect(tagsDef?.type).toBe('multi_select');

    const note = await repo.createNote({ title: '随手想法' });
    expect(note.folder_id).toBeNull();
    expect(note.database_id).toBeNull();
    expect(note.placement_hlc).not.toBe('');

    const outbox = await db.sync_outbox.toArray();
    expect(outbox).toHaveLength(1);
    expect(outbox[0]?.kind).toBe('note_meta');
  });

  it('enforces atomic placement_hlc 3-state mutual exclusivity locally and during concurrent merges', async () => {
    const { repo } = createTestRepo();
    const folder = await repo.createFolder({ name: '工作' });
    const defaultDb = await repo.enableDefaultDatabase({ name: '读书清单' });
    const note = await repo.createNote({ title: '互斥测试' });

    // Move Inbox -> Folder -> Database -> Inbox
    const inFolder = await repo.moveNotePlacement(note.id, {
      folder_id: folder.id,
      database_id: null,
    });
    expect(inFolder.folder_id).toBe(folder.id);
    expect(inFolder.database_id).toBeNull();

    const inDatabase = await repo.moveNotePlacement(note.id, {
      folder_id: null,
      database_id: defaultDb.id,
    });
    expect(inDatabase.folder_id).toBeNull();
    expect(inDatabase.database_id).toBe(defaultDb.id);

    // Reject illegal double non-null
    await expect(
      repo.moveNotePlacement(note.id, {
        folder_id: folder.id,
        database_id: defaultDb.id,
      } as unknown as { folder_id: null; database_id: null }),
    ).rejects.toThrow(/Invalid note placement/);

    // Concurrent offline placement conflict: Device A puts in folder @ hlc1, Device B puts in DB @ hlc2 > hlc1
    const baseNote = { ...note };
    const fromA = {
      ...baseNote,
      folder_id: folder.id,
      database_id: null,
      placement_hlc: '1764201600010-0000-aaaaaaaa',
      updated_hlc: '1764201600010-0000-aaaaaaaa',
    };
    const fromB = {
      ...baseNote,
      folder_id: null,
      database_id: SYS_DEFAULT_DATABASE_ID,
      placement_hlc: '1764201600020-0000-bbbbbbbb',
      updated_hlc: '1764201600020-0000-bbbbbbbb',
    };

    const mergedAB = mergeNoteRecord(fromA, fromB).record;
    const mergedBA = mergeNoteRecord(fromB, fromA).record;
    expect(mergedAB.folder_id).toBeNull();
    expect(mergedAB.database_id).toBe(SYS_DEFAULT_DATABASE_ID);
    expect(mergedBA.folder_id).toBeNull();
    expect(mergedBA.database_id).toBe(SYS_DEFAULT_DATABASE_ID);
  });

  it('merges multi_select via Add-Wins LWW-Element-Set and deduplicates offline tags across devices', async () => {
    // Pure Add-Wins merge test
    const mapA = {
      opt1: { present: true, hlc: '1764201600010-0000-aaaaaaaa' },
      optTie: { present: true, hlc: '1764201600020-0000-aaaaaaaa' },
    };
    const mapB = {
      opt2: { present: true, hlc: '1764201600015-0000-bbbbbbbb' },
      optTie: { present: false, hlc: '1764201600020-0000-aaaaaaaa' },
    };
    const merged = mergeMultiSelectMaps(mapA, mapB);
    expect(merged.opt1?.present).toBe(true);
    expect(merged.opt2?.present).toBe(true);
    expect(merged.optTie?.present).toBe(true); // Add-Wins on equal HLC

    // Two offline devices adding tags to the same note
    const { repo: repoA } = createTestRepo(() => 1764201600000);
    const { repo: repoB } = createTestRepo(() => 1764201601000);
    const sharedNote = await repoA.createNote({ title: '多端标签' });
    await repoB.applyRemoteNoteMeta(sharedNote);

    await repoA.addNoteTag(sharedNote.id, '  工作 ');
    await repoA.addNoteTag(sharedNote.id, '架构');
    await repoB.addNoteTag(sharedNote.id, '工作'); // Duplicate label created offline
    await repoB.addNoteTag(sharedNote.id, '随手记');

    // Sync Tags definition & property value from B into A
    const tagsDefB = await repoB.db.property_definitions.get(SYS_PROP_TAGS_ID);
    const valB = await repoB.db.note_property_values.get([sharedNote.id, SYS_PROP_TAGS_ID]);
    await repoA.applyRemotePropertyDef(tagsDefB!);
    await repoA.applyRemotePropertyValue(valB!);

    const finalTags = await repoA.getNoteTags(sharedNote.id);
    const labels = finalTags.map((t) => t.label.trim()).sort();
    expect(labels).toEqual(['工作', '架构', '随手记']);
    expect(finalTags.find((t) => t.label.trim() === '工作')?.id).toBe(tagOptionId('工作'));
  });

  it('converges enableDefaultDatabase() from two offline islands onto deterministic SYS_DEFAULT_DATABASE_ID', async () => {
    const { repo: repoA } = createTestRepo(() => 1764201600000);
    const { repo: repoB } = createTestRepo(() => 1764201605000);

    const dbA = await repoA.enableDefaultDatabase({ name: '书单' });
    const dbB = await repoB.enableDefaultDatabase({ name: '阅读清单' });

    expect(dbA.id).toBe(SYS_DEFAULT_DATABASE_ID);
    expect(dbB.id).toBe(SYS_DEFAULT_DATABASE_ID);

    await repoA.applyRemoteDatabase(dbB);
    const allDbs = await repoA.db.databases.toArray();
    expect(allDbs).toHaveLength(1);
    expect(allDbs[0]?.id).toBe(SYS_DEFAULT_DATABASE_ID);
    expect(allDbs[0]?.name).toBe('阅读清单');
  });

  it('applies folder Delete-Wins against offline rename/reorder, and revives only on explicit restoreFolder()', async () => {
    let clock = 1764201600000;
    const { repo } = createTestRepo(() => (clock += 100));

    const folder = await repo.createFolder({ name: '旧目录' });
    const originalParentHlc = folder.parent_hlc;

    const renamed = await repo.renameFolder(folder.id, '改名目录');
    expect(renamed.parent_hlc).toBe(originalParentHlc); // rename must not touch parent_hlc

    const deleted = await repo.softDeleteFolder(folder.id);
    expect(deleted.deleted_at).not.toBeNull();

    // Simulate offline peer renaming the already-deleted folder with a newer name_hlc
    const peerRename = {
      ...renamed,
      name: '离线改名',
      name_hlc: '1764201999999-0000-eeeeeeee',
      updated_hlc: '1764201999999-0000-eeeeeeee',
      deleted_at: null,
      deleted_hlc: null,
      revived_hlc: null,
    };
    const mergedAfterRename = mergeFolderRecord(deleted, peerRename);
    expect(mergedAfterRename.deleted_at).not.toBeNull(); // Delete-Wins!
    expect(mergedAfterRename.name).toBe('离线改名');

    // Explicit restore writes revived_hlc > deleted_hlc
    const restored = await repo.restoreFolder(folder.id);
    expect(restored.deleted_at).toBeNull();
    expect(restored.revived_hlc).not.toBeNull();
    expect(restored.revived_hlc! > deleted.deleted_hlc!).toBe(true);
  });

  it('performs tolerant read coercion across schema type changes and evaluates filterAndSortNotes', async () => {
    const { repo } = createTestRepo();
    const fRoot = await repo.createFolder({ name: '项目' });
    const fSub = await repo.createFolder({ name: '前端', parent_id: fRoot.id });
    const dbRec = await repo.enableDefaultDatabase({ name: '阅读' });

    const ratingProp = await repo.createPropertyDefinition({
      database_id: dbRec.id,
      name: '评分',
      type: 'number',
      config: { display: 'rating' },
    });

    const nInbox = await repo.createNote({ title: '随手记 1' });
    const nRoot = await repo.createNote({ title: '项目总览', folder_id: fRoot.id });
    const nSub = await repo.createNote({ title: '前端架构', folder_id: fSub.id });
    const nBook1 = await repo.createNote({ title: 'CSAPP', database_id: dbRec.id });
    const nBook2 = await repo.createNote({ title: 'DDIA', database_id: dbRec.id });

    await repo.setScalarPropertyValue(nBook1.id, ratingProp.id, 'number', 4);
    await repo.setScalarPropertyValue(nBook2.id, ratingProp.id, 'number', 5);
    await repo.addNoteTag(nSub.id, '核心');

    // Folder scope without vs with subfolders
    const rootOnly = await repo.queryNotes({
      scope: { kind: 'folder', id: fRoot.id, include_subfolders: false },
    });
    expect(rootOnly.map((n) => n.id)).toEqual([nRoot.id]);

    const rootAndSubs = await repo.queryNotes({
      scope: { kind: 'folder', id: fRoot.id, include_subfolders: true },
    });
    expect(new Set(rootAndSubs.map((n) => n.id))).toEqual(new Set([nRoot.id, nSub.id]));

    // Database scope + single-layer AND filter + sort desc
    const topBooks = await repo.queryNotes(
      {
        scope: { kind: 'database', id: dbRec.id },
        conditions: [{ field: ratingProp.id, op: 'gte', value: 4 }],
      },
      [{ field: ratingProp.id, direction: 'desc' }],
    );
    expect(topBooks.map((n) => n.title)).toEqual(['DDIA', 'CSAPP']);

    // Inbox scope includes Inbox note and excludes folder/database notes
    const inboxNotes = await repo.queryNotes({ scope: { kind: 'inbox' } });
    expect(inboxNotes.map((n) => n.id)).toEqual([nInbox.id]);

    // Tolerant coercion: select -> multi_select, invalid text -> number
    const selectVal = await repo.setScalarPropertyValue(nBook1.id, 'prop-sel', 'select', 'opt-a');
    expect(coercePropertyValue(selectVal, 'multi_select')).toEqual({
      value: ['opt-a'],
      coerced: true,
    });
    const badTextVal = await repo.setScalarPropertyValue(nBook1.id, 'prop-txt', 'text', 'not-a-num');
    expect(coercePropertyValue(badTextVal, 'number')).toEqual({
      value: null,
      coerced: true,
      invalidRaw: 'not-a-num',
    });
  });
});

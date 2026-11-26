import { strFromU8, unzipSync } from 'fflate';
import { afterEach, describe, expect, it } from 'vitest';
import * as Y from 'yjs';
import { MoteRepository, createMoteDB, type MoteDB } from '../db';
import { BlobStore, YjsManager } from '../sync';
import { exportWorkspaceToZip } from './index';

let dbCounter = 0;
const openDbs: MoteDB[] = [];

afterEach(async () => {
  while (openDbs.length > 0) {
    const db = openDbs.pop()!;
    db.close();
    await db.delete();
  }
});

describe('export/exporter (Markdown + Attachments Zip)', () => {
  it('exports effective folder tree, Inbox/, Database/ with YAML frontmatter, and referenced CAS assets', async () => {
    const db = createMoteDB(`mote_export_test_${Date.now()}_${++dbCounter}`);
    openDbs.push(db);
    const repo = new MoteRepository(db);
    const yjsManager = new YjsManager(repo, { debounceMs: 10 });
    const blobStore = new BlobStore(db);

    // Build nested folders including a soft-deleted intermediate folder
    const fWork = await repo.createFolder({ name: '工作' });
    const fDeletedMid = await repo.createFolder({ name: '临时归档', parent_id: fWork.id });
    const fSpec = await repo.createFolder({ name: '架构文档', parent_id: fDeletedMid.id });
    await repo.softDeleteFolder(fDeletedMid.id);

    // 1. Folder note (with embedded Yjs heading + CAS image)
    const imgBytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10, 1, 2, 3]);
    const savedImg = await blobStore.saveLocalBlob(imgBytes, { mimeType: 'image/png' });

    const nFolder = await repo.createNote({ title: '同步协议设计', folder_id: fSpec.id });
    await repo.addNoteTag(nFolder.id, '核心');
    const session = await yjsManager.openNote(nFolder.id);
    const frag = session.ydoc.getXmlFragment('content');
    const h2 = new Y.XmlElement('heading');
    h2.setAttribute('level', '2');
    h2.insert(0, [new Y.XmlText('设计目标')]);
    const para = new Y.XmlElement('paragraph');
    para.insert(0, [new Y.XmlText('离线优先，多端一致。')]);
    const imgNode = new Y.XmlElement('image');
    imgNode.setAttribute('data-sha256', savedImg.record.sha256);
    imgNode.setAttribute('alt', '架构图');
    frag.insert(0, [h2, para, imgNode]);
    await session.flush();
    await session.release();

    // 2. Inbox note
    await repo.createNote({ title: '灵感碎片', plain_text: '随手记一句话' });

    // 3. Database note with custom properties
    const defaultDb = await repo.enableDefaultDatabase({ name: '读书清单' });
    const authorProp = await repo.createPropertyDefinition({
      database_id: defaultDb.id,
      name: '作者',
      type: 'text',
    });
    const ratingProp = await repo.createPropertyDefinition({
      database_id: defaultDb.id,
      name: '评分',
      type: 'number',
      config: { display: 'rating' },
    });
    const nDb = await repo.createNote({
      title: 'DDIA 笔记',
      database_id: defaultDb.id,
      plain_text: '数据密集型应用系统设计精华',
    });
    await repo.setScalarPropertyValue(nDb.id, authorProp.id, 'text', 'Martin Kleppmann');
    await repo.setScalarPropertyValue(nDb.id, ratingProp.id, 'number', 5);
    await repo.addNoteTag(nDb.id, '分布式');

    const exported = await exportWorkspaceToZip(repo, blobStore);
    expect(exported.noteCount).toBe(3);
    expect(exported.blobCount).toBe(1);

    const files = unzipSync(exported.zipBytes);
    const paths = Object.keys(files).sort();

    // Deleted mid folder skipped -> fSpec attaches directly under 工作/
    expect(paths).toContain('工作/架构文档/同步协议设计.md');
    expect(paths).toContain('Inbox/灵感碎片.md');
    expect(paths).toContain('Database/DDIA 笔记.md');
    expect(paths).toContain(`assets/${savedImg.record.sha256}.png`);

    // Check Folder note Markdown & relative asset path (depth 2 -> ../../assets/...)
    const folderMd = strFromU8(files['工作/架构文档/同步协议设计.md']!);
    expect(folderMd).toContain('tags: [核心]');
    expect(folderMd).toContain('## 设计目标');
    expect(folderMd).toContain(`![架构图](../../assets/${savedImg.record.sha256}.png)`);

    // Check Database note YAML frontmatter
    const dbMd = strFromU8(files['Database/DDIA 笔记.md']!);
    expect(dbMd).toContain('database: 读书清单');
    expect(dbMd).toContain('作者: Martin Kleppmann');
    expect(dbMd).toContain('评分: 5');
    expect(dbMd).toContain('tags: [分布式]');

    // Verify exported asset bytes match exact original binary
    expect(Array.from(files[`assets/${savedImg.record.sha256}.png`]!)).toEqual(Array.from(imgBytes));
  });
});

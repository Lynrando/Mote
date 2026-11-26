import { strToU8, zipSync } from 'fflate';
import * as Y from 'yjs';
import { SYS_PROP_TAGS_ID } from '../core/constants';
import { ResolveFolderTree, type FolderTreeIndex } from '../core/folderTree';
import { parsePropertyConfig } from '../db/merge';
import { coercePropertyValue } from '../db/properties';
import type { MoteRepository } from '../db/repository';
import type {
  DatabaseRecord,
  FolderRecord,
  NotePropertyValueRecord,
  NoteRecord,
  NoteYjsStateRecord,
  PropertyDefinitionRecord,
} from '../db/types';
import type { BlobStore } from '../sync/blobStore';

export interface WorkspaceExportResult {
  zipBytes: Uint8Array;
  filePaths: string[];
  noteCount: number;
  blobCount: number;
}

const MIME_TO_EXT: Record<string, string> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/jpg': 'jpg',
  'image/webp': 'webp',
  'image/gif': 'gif',
  'image/svg+xml': 'svg',
  'application/pdf': 'pdf',
  'text/plain': 'txt',
};

function sanitizePathSegment(name: string, fallback: string): string {
  const cleaned = name
    .replace(/[/\\:*?"<>|\u0000-\u001f]/g, '_')
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/\.+$/, '');
  return cleaned || fallback;
}

function escapeYamlString(value: string): string {
  if (
    value === '' ||
    /[:#[\]{}&*!|>'"%@`\n\r]/.test(value) ||
    /^\s|\s$/.test(value) ||
    /^(true|false|null|yes|no|~|\d+(\.\d+)?)$/i.test(value)
  ) {
    return JSON.stringify(value);
  }
  return value;
}

function formatYamlValue(val: unknown): string {
  if (val === null || val === undefined) return 'null';
  if (typeof val === 'boolean' || typeof val === 'number') return String(val);
  if (Array.isArray(val)) {
    if (val.length === 0) return '[]';
    return `[${val.map((v) => escapeYamlString(String(v))).join(', ')}]`;
  }
  return escapeYamlString(String(val));
}

function inlineTextOf(node: Y.XmlElement | Y.XmlFragment): string {
  let out = '';
  for (const child of node.toArray()) {
    if (typeof child === 'string') {
      out += child;
    } else if (child instanceof Y.XmlText) {
      out += String(child.toString());
    } else if (child instanceof Y.XmlElement) {
      out += inlineTextOf(child);
    }
  }
  return out;
}

function renderXmlBlocksToMarkdown(
  container: Y.XmlFragment | Y.XmlElement,
  assetPathResolver: (sha256: string) => string,
  referencedBlobs: Set<string>,
  indent: string = '',
): string {
  const blocks: string[] = [];

  for (const child of container.toArray()) {
    if (child instanceof Y.XmlText) {
      const txt = String(child.toString()).trim();
      if (txt) blocks.push(txt);
      continue;
    }
    if (!(child instanceof Y.XmlElement)) continue;

    const tag = child.nodeName.toLowerCase();
    if (tag === 'heading') {
      const level = Math.max(1, Math.min(6, Number(child.getAttribute('level') ?? 1)));
      blocks.push(`${'#'.repeat(level)} ${inlineTextOf(child)}`);
    } else if (tag === 'paragraph') {
      blocks.push(inlineTextOf(child));
    } else if (tag === 'blockquote') {
      const inner = renderXmlBlocksToMarkdown(child, assetPathResolver, referencedBlobs);
      blocks.push(
        inner
          .split('\n')
          .map((line) => `> ${line}`)
          .join('\n'),
      );
    } else if (tag === 'codeblock') {
      const lang = String(child.getAttribute('language') ?? '');
      blocks.push(`\`\`\`${lang}\n${inlineTextOf(child)}\n\`\`\``);
    } else if (tag === 'horizontalrule') {
      blocks.push('---');
    } else if (tag === 'bulletlist') {
      const items: string[] = [];
      for (const li of child.toArray()) {
        if (li instanceof Y.XmlElement) {
          const text = inlineTextOf(li);
          items.push(`${indent}- ${text}`);
        }
      }
      if (items.length > 0) blocks.push(items.join('\n'));
    } else if (tag === 'orderedlist') {
      const items: string[] = [];
      let idx = 1;
      for (const li of child.toArray()) {
        if (li instanceof Y.XmlElement) {
          items.push(`${indent}${idx}. ${inlineTextOf(li)}`);
          idx += 1;
        }
      }
      if (items.length > 0) blocks.push(items.join('\n'));
    } else if (tag === 'tasklist') {
      const items: string[] = [];
      for (const ti of child.toArray()) {
        if (ti instanceof Y.XmlElement) {
          const checkedAttr = ti.getAttribute('checked') as unknown;
          const checked = checkedAttr === true || checkedAttr === 'true';
          items.push(`${indent}- [${checked ? 'x' : ' '}] ${inlineTextOf(ti)}`);
        }
      }
      if (items.length > 0) blocks.push(items.join('\n'));
    } else if (tag === 'image' || tag === 'moteimage') {
      const sha = String(
        child.getAttribute('data-sha256') ??
          child.getAttribute('sha256') ??
          child.getAttribute('blobHash') ??
          '',
      ).toLowerCase();
      const alt = String(child.getAttribute('alt') ?? child.getAttribute('caption') ?? '');
      if (sha && /^[0-9a-f]{64}$/.test(sha)) {
        referencedBlobs.add(sha);
        blocks.push(`![${alt}](${assetPathResolver(sha)})`);
      } else {
        const src = String(child.getAttribute('src') ?? '');
        if (src) blocks.push(`![${alt}](${src})`);
      }
    } else {
      const text = inlineTextOf(child).trim();
      if (text) blocks.push(text);
    }
  }

  return blocks.join('\n\n').trim();
}

function extractBodyMarkdownFromState(
  note: NoteRecord,
  yjsState: NoteYjsStateRecord | undefined,
  assetPathResolver: (sha256: string) => string,
  referencedBlobs: Set<string>,
): string {
  if (yjsState && (yjsState.snapshot_bytes || yjsState.pending_updates.length > 0)) {
    const doc = new Y.Doc();
    try {
      if (yjsState.snapshot_bytes && yjsState.snapshot_bytes.byteLength > 0) {
        Y.applyUpdate(doc, yjsState.snapshot_bytes);
      }
      for (const u of yjsState.pending_updates) {
        if (u.byteLength > 0) Y.applyUpdate(doc, u);
      }
      const md = renderXmlBlocksToMarkdown(
        doc.getXmlFragment('content'),
        assetPathResolver,
        referencedBlobs,
      );
      if (md) return md;
    } finally {
      doc.destroy();
    }
  }

  if (note.cover_blob_hash && /^[0-9a-f]{64}$/i.test(note.cover_blob_hash)) {
    referencedBlobs.add(note.cover_blob_hash.toLowerCase());
  }
  return note.plain_text;
}

function buildFolderDirectoryPaths(
  folders: readonly FolderRecord[],
  tree: FolderTreeIndex,
): Map<string, string> {
  const folderById = new Map(folders.map((f) => [f.id, f]));
  const pathById = new Map<string, string>();
  const usedPaths = new Set<string>(['inbox', 'database', 'assets']);

  const visit = (parentId: string | null, prefix: string): void => {
    const children = tree.childrenMap.get(parentId) ?? [];
    for (const fid of children) {
      const folder = folderById.get(fid);
      if (!folder) continue;
      const baseSeg = sanitizePathSegment(folder.name, `folder-${fid.slice(0, 6)}`);
      let candidate = prefix ? `${prefix}/${baseSeg}` : baseSeg;
      let suffix = 2;
      while (usedPaths.has(candidate.toLowerCase())) {
        candidate = prefix ? `${prefix}/${baseSeg} (${suffix})` : `${baseSeg} (${suffix})`;
        suffix += 1;
      }
      usedPaths.add(candidate.toLowerCase());
      pathById.set(fid, candidate);
      visit(fid, candidate);
    }
  };

  visit(null, '');
  return pathById;
}

function buildYamlFrontmatter(
  note: NoteRecord,
  database: DatabaseRecord | undefined,
  propDefs: Map<string, PropertyDefinitionRecord>,
  propVals: readonly NotePropertyValueRecord[],
): string {
  const lines: string[] = ['---'];
  lines.push(`id: ${escapeYamlString(note.id)}`);
  if (note.title) {
    lines.push(`title: ${escapeYamlString(note.title)}`);
  }
  lines.push(`created_at: ${escapeYamlString(new Date(note.created_at).toISOString())}`);
  if (note.pinned === 1) {
    lines.push('pinned: true');
  }
  if (database) {
    lines.push(`database: ${escapeYamlString(database.name)}`);
  }

  const tagsVal = propVals.find((v) => v.property_id === SYS_PROP_TAGS_ID && v.deleted_at === null);
  const tagsDef = propDefs.get(SYS_PROP_TAGS_ID);
  if (tagsVal && tagsDef) {
    const coerced = coercePropertyValue(tagsVal, 'multi_select');
    const options = parsePropertyConfig(tagsDef.config_json).options ?? {};
    const labels = (Array.isArray(coerced.value) ? coerced.value : [])
      .map((optId) => options[optId]?.label ?? optId)
      .filter((s) => s.length > 0);
    if (labels.length > 0) {
      lines.push(`tags: ${formatYamlValue(labels)}`);
    }
  }

  // Export all non-tag custom properties (especially for Database notes)
  const customEntries: Array<{ key: string; value: unknown }> = [];
  for (const val of propVals) {
    if (val.deleted_at !== null || val.property_id === SYS_PROP_TAGS_ID) continue;
    const def = propDefs.get(val.property_id);
    if (!def || def.deleted_at !== null) continue;
    const coerced = coercePropertyValue(val, def.type);
    if (coerced.value === null) continue;
    if (Array.isArray(coerced.value) && coerced.value.length === 0) continue;

    let displayVal: unknown = coerced.value;
    if (def.type === 'select' && typeof coerced.value === 'string') {
      const opts = parsePropertyConfig(def.config_json).options ?? {};
      displayVal = opts[coerced.value]?.label ?? coerced.value;
    } else if (def.type === 'multi_select' && Array.isArray(coerced.value)) {
      const opts = parsePropertyConfig(def.config_json).options ?? {};
      displayVal = coerced.value.map((id) => opts[id]?.label ?? id);
    }

    const yamlKey = def.name.trim().replace(/[:\n\r]/g, '_') || def.id;
    customEntries.push({ key: yamlKey, value: displayVal });
  }

  customEntries.sort((a, b) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
  for (const entry of customEntries) {
    lines.push(`${escapeYamlString(entry.key)}: ${formatYamlValue(entry.value)}`);
  }

  lines.push('---');
  return lines.join('\n');
}

/**
 * Exports a single note as Markdown with YAML frontmatter (useful for single-note export / copy).
 */
export async function exportSingleNoteMarkdown(
  repo: MoteRepository,
  noteId: string,
): Promise<{ filename: string; markdown: string; blobHashes: string[] }> {
  await repo.init();
  const db = repo.db;
  const note = await db.notes.get(noteId);
  if (!note) throw new Error(`Note not found: ${noteId}`);

  const [yjsState, propDefsArr, propVals, database] = await Promise.all([
    db.note_yjs_states.get(noteId),
    db.property_definitions.toArray(),
    db.note_property_values.where('note_id').equals(noteId).toArray(),
    note.database_id ? db.databases.get(note.database_id) : Promise.resolve(undefined),
  ]);

  const propDefs = new Map(propDefsArr.map((d) => [d.id, d]));
  const referencedBlobs = new Set<string>();
  const body = extractBodyMarkdownFromState(
    note,
    yjsState,
    (sha) => `assets/${sha}`,
    referencedBlobs,
  );
  const frontmatter = buildYamlFrontmatter(note, database, propDefs, propVals);
  const heading = note.title ? `# ${note.title}\n\n` : '';
  const markdown = `${frontmatter}\n\n${heading}${body}\n`;
  const filename = `${sanitizePathSegment(note.title, `note-${note.id.slice(0, 8)}`)}.md`;

  return {
    filename,
    markdown,
    blobHashes: Array.from(referencedBlobs),
  };
}

/**
 * Exports the entire workspace as a standard Markdown + Attachments `.zip` archive using `fflate`.
 *
 * Directory layout (per #24 & #29):
 * - Folder notes -> real nested directory tree computed from `ResolveFolderTree` (`effective_parent_id`)
 * - Inbox notes (including notes orphaned by deleted top-level folders) -> `Inbox/`
 * - Database notes -> `Database/` with full YAML Frontmatter for database & custom properties
 * - Attachments -> `assets/<sha256>.<ext>` referenced via relative Markdown paths
 */
export async function exportWorkspaceToZip(
  repo: MoteRepository,
  blobStore?: BlobStore,
  opts?: { includeTrash?: boolean },
): Promise<WorkspaceExportResult> {
  await repo.init();
  const db = repo.db;

  const [allFolders, allNotes, allDatabases, allPropDefs, allPropVals, allYjsStates, allBlobs] =
    await Promise.all([
      db.folders.toArray(),
      db.notes.toArray(),
      db.databases.toArray(),
      db.property_definitions.toArray(),
      db.note_property_values.toArray(),
      db.note_yjs_states.toArray(),
      db.blobs.toArray(),
    ]);

  const tree = ResolveFolderTree(allFolders);
  const folderPathMap = buildFolderDirectoryPaths(allFolders, tree);
  const dbById = new Map(allDatabases.map((d) => [d.id, d]));
  const propDefById = new Map(allPropDefs.map((p) => [p.id, p]));
  const yjsByNoteId = new Map(allYjsStates.map((s) => [s.note_id, s]));
  const blobMetaBySha = new Map(allBlobs.map((b) => [b.sha256, b]));

  const propValsByNote = new Map<string, NotePropertyValueRecord[]>();
  for (const pv of allPropVals) {
    let list = propValsByNote.get(pv.note_id);
    if (!list) {
      list = [];
      propValsByNote.set(pv.note_id, list);
    }
    list.push(pv);
  }

  const notesToExport = opts?.includeTrash
    ? allNotes
    : allNotes.filter((n) => n.deleted_at === null);

  const zipEntries: Record<string, Uint8Array> = {};
  const usedFilePaths = new Set<string>();
  const referencedBlobs = new Set<string>();

  const blobFilename = (sha: string): string => {
    const meta = blobMetaBySha.get(sha);
    const ext = meta?.mime_type ? (MIME_TO_EXT[meta.mime_type.toLowerCase()] ?? 'bin') : 'bin';
    return `${sha}.${ext}`;
  };

  for (const note of notesToExport) {
    let dirPath: string;
    if (note.deleted_at !== null) {
      dirPath = 'Trash';
    } else if (note.database_id !== null) {
      dirPath = 'Database';
    } else {
      const effectiveFolderId = tree.resolveNoteFolder(note);
      if (effectiveFolderId && folderPathMap.has(effectiveFolderId)) {
        dirPath = folderPathMap.get(effectiveFolderId)!;
      } else {
        dirPath = 'Inbox';
      }
    }

    const depth = dirPath.split('/').length;
    const assetPrefix = '../'.repeat(depth) + 'assets/';
    const baseName = sanitizePathSegment(note.title, `note-${note.id.slice(0, 8)}`);
    let filePath = `${dirPath}/${baseName}.md`;
    let dup = 2;
    while (usedFilePaths.has(filePath.toLowerCase())) {
      filePath = `${dirPath}/${baseName}-${dup}.md`;
      dup += 1;
    }
    usedFilePaths.add(filePath.toLowerCase());

    const noteVals = propValsByNote.get(note.id) ?? [];
    const database = note.database_id ? dbById.get(note.database_id) : undefined;
    const frontmatter = buildYamlFrontmatter(note, database, propDefById, noteVals);
    const body = extractBodyMarkdownFromState(
      note,
      yjsByNoteId.get(note.id),
      (sha) => `${assetPrefix}${blobFilename(sha)}`,
      referencedBlobs,
    );
    const heading = note.title ? `# ${note.title}\n\n` : '';
    const content = `${frontmatter}\n\n${heading}${body}\n`;

    zipEntries[filePath] = strToU8(content);
  }

  let exportedBlobCount = 0;
  for (const sha of referencedBlobs) {
    let bytes: Uint8Array | null = null;
    if (blobStore) {
      const local = await blobStore.getLocalBlobBytes(sha);
      bytes = local?.bytes ?? null;
    } else {
      const meta = blobMetaBySha.get(sha);
      if (meta?.blob_data && (meta.blob_data instanceof Uint8Array || ArrayBuffer.isView(meta.blob_data))) {
        const view = meta.blob_data as ArrayBufferView;
        bytes = new Uint8Array(view.buffer.slice(view.byteOffset, view.byteOffset + view.byteLength));
      } else if (meta?.blob_data && typeof (meta.blob_data as Blob).arrayBuffer === 'function') {
        bytes = new Uint8Array(await (meta.blob_data as Blob).arrayBuffer());
      }
    }

    if (bytes) {
      zipEntries[`assets/${blobFilename(sha)}`] = bytes;
      exportedBlobCount += 1;
    }
  }

  const zipBytes = zipSync(zipEntries, { level: 6 });
  const filePaths = Object.keys(zipEntries).sort();

  return {
    zipBytes,
    filePaths,
    noteCount: notesToExport.length,
    blobCount: exportedBlobCount,
  };
}

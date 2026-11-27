import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from './App';
import type { JSONContent } from '@tiptap/react';
import type {
  CreateFolderInput,
  CreateNoteInput,
  CreatePropertyInput,
  CreateTemplateInput,
  CreateViewInput,
  CreateWhiteboardInput,
  ImportMarkdownInput,
  InstantiateTemplateInput,
  ListWhiteboardsOptions,
  MoteApi,
  NoteBacklinksResponse,
  PatchFolderInput,
  PatchNoteInput,
  PatchPropertyInput,
  PatchTemplateInput,
  PatchViewInput,
  PatchWhiteboardInput,
  SaveNoteAsTemplateInput,
} from './api/client';
import {
  RECENT_NOTE_IDS_STORAGE_KEY,
  ResolveFolderTree,
  SYS_DEFAULT_DATABASE_ID,
  SYS_DEFAULT_DATABASE_NAME,
  SYS_PROP_TAGS_ID,
  SYS_PROP_TAGS_NAME,
  encodeScalarValue,
  normalizeTagLabel,
  type BacklinkItem,
  type DatabaseRecord,
  type DesktopSettings,
  type DesktopSettingsPatch,
  type FolderRecord,
  type ImportResult,
  type NoteDetail,
  type NoteHeadingItem,
  type NotePropertyValueRecord,
  type NoteRevisionDetail,
  type NoteRevisionSummary,
  type OutlinkItem,
  type PropertyDefinitionRecord,
  type PropertyOption,
  type PropertyType,
  type SearchResult,
  type ServerChangeEvent,
  type ServerMeta,
  type TemplatePropertyDraft,
  type TemplateRecord,
  type TemplateScope,
  type UploadedBlobResponse,
  type ViewRecord,
  type WhiteboardRecord,
  type WhiteboardSummary,
  type WorkspaceSnapshot,
} from './core';
import type { UploadedBlobInfo } from './editor/types';

/**
 * Clean in-memory mock implementing the exact local Go REST + SSE contract.
 */
class MockMoteApi implements MoteApi {
  readonly baseUrl = 'http://127.0.0.1:5230';
  private seq = 0;
  private listeners = new Set<(ev: ServerChangeEvent) => void>();

  folders: FolderRecord[] = [];
  databases: DatabaseRecord[] = [];
  propertyDefinitions: PropertyDefinitionRecord[] = [
    {
      id: SYS_PROP_TAGS_ID,
      database_id: null,
      name: SYS_PROP_TAGS_NAME,
      type: 'multi_select',
      config_json: JSON.stringify({ options: {} }),
      sort_order: 'a0',
      created_at: 1000,
      updated_at: 1000,
      deleted_at: null,
    },
  ];
  views: ViewRecord[] = [];
  templates: TemplateRecord[] = [];
  notes = new Map<string, NoteDetail>();
  whiteboards = new Map<string, WhiteboardRecord>();
  revisions = new Map<string, NoteRevisionDetail[]>();
  desktopSettings: DesktopSettings = {
    quicknote_hotkey: 'Alt+Space',
    hide_on_close: true,
    auto_localize_images: true,
  };
  propertyValues = new Map<string, NotePropertyValueRecord>();
  instantiateCalls: Array<{ id: string; input: InstantiateTemplateInput }> = [];
  patchCalls: Array<{ id: string; input: PatchNoteInput }> = [];
  importMarkdownCalls: ImportMarkdownInput[] = [];
  importZipCalls: Array<{ filename: string; folderId?: string | null }> = [];
  fetchExternalImageCalls: string[] = [];
  desktopPatchCalls: DesktopSettingsPatch[] = [];

  private buildFolderPath(folderId: string | null): string {
    if (!folderId) return '';
    const tree = ResolveFolderTree(this.folders);
    const byId = new Map(this.folders.map((f) => [f.id, f]));
    const effId = tree.resolveNoteFolder({ folder_id: folderId, database_id: null });
    if (!effId) return '';
    const segs: string[] = [];
    for (const ancId of tree.ancestorIds(effId)) {
      const f = byId.get(ancId);
      if (f) segs.push(f.name);
    }
    const cur = byId.get(effId);
    if (cur) segs.push(cur.name);
    return segs.join('/');
  }

  private extractText(node: JSONContent | null | undefined): string {
    if (!node) return '';
    if (node.type === 'text') return node.text ?? '';
    if (node.type === 'noteLink') {
      const lbl = typeof node.attrs?.label === 'string' ? node.attrs.label : '';
      const heading = typeof node.attrs?.heading === 'string' ? node.attrs.heading : '';
      return heading ? `${lbl}#${heading}` : lbl;
    }
    if (!Array.isArray(node.content)) return '';
    return node.content.map((child) => this.extractText(child)).join('');
  }

  private extractLinksFromNote(note: NoteDetail): Array<{
    targetId: string | null;
    label: string;
    heading: string;
    context: string;
  }> {
    const out: Array<{ targetId: string | null; label: string; heading: string; context: string }> =
      [];
    const walk = (node: JSONContent | null | undefined, blockText: string) => {
      if (!node) return;
      const nextBlockText =
        node.type === 'paragraph' || node.type === 'heading' || node.type === 'listItem'
          ? this.extractText(node).slice(0, 160)
          : blockText;
      if (node.type === 'noteLink') {
        const targetId =
          typeof node.attrs?.targetId === 'string' && node.attrs.targetId.trim()
            ? node.attrs.targetId.trim()
            : null;
        const label = typeof node.attrs?.label === 'string' ? node.attrs.label.trim() : '';
        const heading = typeof node.attrs?.heading === 'string' ? node.attrs.heading.trim() : '';
        out.push({ targetId, label, heading, context: nextBlockText });
        return;
      }
      if (Array.isArray(node.content)) {
        for (const child of node.content) {
          walk(child, nextBlockText);
        }
      }
    };
    walk(note.content_json, '');
    return out;
  }

  private computeLinkIndex() {
    const liveNotes = Array.from(this.notes.values()).filter((n) => n.deleted_at === null);
    const liveById = new Map(liveNotes.map((n) => [n.id, n]));
    const backlinksByTarget = new Map<string, BacklinkItem[]>();
    const outlinksBySource = new Map<string, OutlinkItem[]>();

    for (const src of liveNotes) {
      const links = this.extractLinksFromNote(src);
      const seenOut = new Set<string>();
      for (const link of links) {
        let target: NoteDetail | undefined;
        if (link.targetId) {
          target = liveById.get(link.targetId);
        } else if (link.label) {
          target = liveNotes.find(
            (n) => n.id !== src.id && n.title.trim().toLowerCase() === link.label.toLowerCase(),
          );
        }
        if (target && target.id === src.id) continue;

        const outKey = `${target?.id ?? link.label}:${link.heading}`;
        if (!seenOut.has(outKey)) {
          seenOut.add(outKey);
          const outArr = outlinksBySource.get(src.id) ?? [];
          outArr.push({
            note_id: target?.id ?? '',
            title: target?.title || link.label,
            folder_id: target?.folder_id ?? null,
            folder_path: target ? this.buildFolderPath(target.folder_id) : '',
            heading: link.heading,
            exists: Boolean(target),
          });
          outlinksBySource.set(src.id, outArr);
        }

        if (target) {
          const blArr = backlinksByTarget.get(target.id) ?? [];
          if (!blArr.some((b) => b.note_id === src.id && b.heading === link.heading)) {
            blArr.push({
              note_id: src.id,
              title: src.title,
              excerpt: src.excerpt,
              folder_id: src.folder_id,
              folder_path: this.buildFolderPath(src.folder_id),
              heading: link.heading,
              context: link.context,
              updated_at: src.updated_at,
            });
            backlinksByTarget.set(target.id, blArr);
          }
        }
      }
    }

    const backlinkCounts: Record<string, number> = {};
    for (const [targetId, items] of backlinksByTarget.entries()) {
      if (items.length > 0) backlinkCounts[targetId] = items.length;
    }

    return { backlinksByTarget, outlinksBySource, backlinkCounts };
  }

  private nextId(prefix: string): string {
    return `${prefix}-${++this.seq}`;
  }

  emitEvent(ev: ServerChangeEvent) {
    for (const fn of this.listeners) fn(ev);
  }

  private ensureTagOptions(labels: string[]): string[] {
    const tagsDef = this.propertyDefinitions.find((p) => p.id === SYS_PROP_TAGS_ID)!;
    const cfg = JSON.parse(tagsDef.config_json) as { options: Record<string, PropertyOption> };
    const options = cfg.options ?? {};
    const ids: string[] = [];
    for (const label of labels) {
      const norm = normalizeTagLabel(label);
      if (!norm) continue;
      let existing = Object.values(options).find((o) => normalizeTagLabel(o.label) === norm);
      if (!existing) {
        const id = `tag-${norm}`;
        existing = { id, label: label.trim(), color: 'slate', order: norm };
        options[id] = existing;
      }
      ids.push(existing.id);
    }
    tagsDef.config_json = JSON.stringify({ ...cfg, options });
    return ids;
  }

  async getMeta(): Promise<ServerMeta> {
    return {
      app: 'mote',
      mode: 'local',
      version: '0.2.0',
      data_dir: '/Users/test/.mote',
      mcp_endpoint: '/mcp',
    };
  }

  async getDesktopSettings(): Promise<DesktopSettings> {
    return { ...this.desktopSettings };
  }

  async patchDesktopSettings(patch: DesktopSettingsPatch): Promise<DesktopSettings> {
    this.desktopPatchCalls.push({ ...patch });
    this.desktopSettings = { ...this.desktopSettings, ...patch };
    return { ...this.desktopSettings };
  }

  async getNoteHeadings(noteId: string): Promise<NoteHeadingItem[]> {
    const note = this.notes.get(noteId);
    if (!note?.content_json) return [];
    const out: NoteHeadingItem[] = [];
    const walk = (node: JSONContent | null | undefined) => {
      if (!node) return;
      if (node.type === 'heading') {
        const text = this.extractText(node).trim();
        if (text) {
          out.push({ text, level: Number(node.attrs?.level ?? 1), kind: 'heading' });
        }
      } else if (node.type === 'toggleHeading') {
        const summary = node.content?.find((c) => c.type === 'toggleHeadingSummary');
        const text = this.extractText(summary).trim();
        if (text) {
          out.push({ text, level: Number(node.attrs?.level ?? 1), kind: 'toggleHeading' });
        }
      }
      if (Array.isArray(node.content)) {
        for (const child of node.content) walk(child);
      }
    };
    walk(note.content_json);
    return out;
  }

  seedRevision(noteId: string, rev: NoteRevisionDetail): void {
    const list = this.revisions.get(noteId) ?? [];
    list.unshift(structuredClone(rev));
    this.revisions.set(noteId, list);
  }

  async listNoteRevisions(noteId: string): Promise<NoteRevisionSummary[]> {
    const list = this.revisions.get(noteId) ?? [];
    return list.map(({ content_json: _cj, ...summary }) => ({ ...summary }));
  }

  async getNoteRevision(noteId: string, revId: string): Promise<NoteRevisionDetail> {
    const list = this.revisions.get(noteId) ?? [];
    const found = list.find((r) => r.id === revId);
    if (!found) throw new Error('Revision not found');
    return structuredClone(found);
  }

  async restoreNoteRevision(noteId: string, revId: string): Promise<NoteDetail> {
    const note = this.notes.get(noteId);
    if (!note) throw new Error('Note not found');
    const rev = await this.getNoteRevision(noteId, revId);
    // Backup current before restore
    this.seedRevision(noteId, {
      id: this.nextId('rev'),
      note_id: noteId,
      title: note.title,
      excerpt: note.excerpt,
      plain_text: note.plain_text,
      content_json: note.content_json ? structuredClone(note.content_json) : null,
      reason: 'before_restore',
      created_at: Date.now(),
    });
    note.title = rev.title;
    note.content_json = rev.content_json ? structuredClone(rev.content_json) : null;
    note.plain_text = rev.plain_text;
    note.excerpt = rev.excerpt;
    note.updated_at = Date.now();
    return this.getNote(noteId);
  }

  async getWorkspace(): Promise<WorkspaceSnapshot> {
    const summaries = Array.from(this.notes.values()).map(
      ({ content_json: _cj, plain_text: _pt, properties: _pr, ...summary }) => ({ ...summary }),
    );
    const tagCounts = new Map<string, number>();
    const tagsDef = this.propertyDefinitions.find((p) => p.id === SYS_PROP_TAGS_ID);
    const cfg = tagsDef
      ? (JSON.parse(tagsDef.config_json) as { options?: Record<string, PropertyOption> })
      : {};
    for (const n of summaries) {
      if (n.deleted_at !== null) continue;
      for (const lbl of n.tags) {
        const opt = Object.values(cfg.options ?? {}).find(
          (o) => normalizeTagLabel(o.label) === normalizeTagLabel(lbl),
        );
        if (opt) tagCounts.set(opt.id, (tagCounts.get(opt.id) ?? 0) + 1);
      }
    }
    const tags = Object.values(cfg.options ?? {})
      .map((o) => ({ id: o.id, label: o.label, color: o.color, count: tagCounts.get(o.id) ?? 0 }))
      .filter((t) => t.count > 0);

    const { backlinkCounts } = this.computeLinkIndex();

    return {
      folders: this.folders.map((f) => ({ ...f })),
      databases: this.databases.map((d) => ({ ...d })),
      property_definitions: this.propertyDefinitions.map((p) => ({ ...p })),
      views: this.views.map((v) => ({ ...v })),
      notes: summaries,
      property_values: Array.from(this.propertyValues.values()).map((pv) => ({ ...pv })),
      tags,
      templates: this.templates.filter((t) => t.deleted_at === null).map((t) => structuredClone(t)),
      backlink_counts: backlinkCounts,
      whiteboards: Array.from(this.whiteboards.values())
        .filter((w) => w.deleted_at === null)
        .map(({ scene_json: _sj, ...summary }) => ({ ...summary })),
    };
  }

  async getNote(id: string): Promise<NoteDetail> {
    const n = this.notes.get(id);
    if (!n) throw new Error('Note not found');
    const { backlinksByTarget, outlinksBySource } = this.computeLinkIndex();
    return structuredClone({
      ...n,
      backlinks: backlinksByTarget.get(id) ?? [],
      outlinks: outlinksBySource.get(id) ?? [],
    });
  }

  async getBacklinks(noteId: string): Promise<NoteBacklinksResponse> {
    const { backlinksByTarget, outlinksBySource } = this.computeLinkIndex();
    return structuredClone({
      backlinks: backlinksByTarget.get(noteId) ?? [],
      outlinks: outlinksBySource.get(noteId) ?? [],
    });
  }

  async createNote(input: CreateNoteInput = {}): Promise<NoteDetail> {
    const now = Date.now() + this.seq;
    const id = this.nextId('note');
    const plain = input.content ?? '';
    const contentJson =
      input.content_json ??
      (plain
        ? { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: plain }] }] }
        : { type: 'doc', content: [{ type: 'paragraph' }] });
    const tags = input.tags ?? [];
    const detail: NoteDetail = {
      id,
      folder_id: input.database_id ? null : input.folder_id ?? null,
      database_id: input.database_id ?? null,
      title: input.title ?? '',
      excerpt: plain.slice(0, 200),
      plain_text: plain,
      content_json: contentJson,
      cover_blob_hash: '',
      pinned: Boolean(input.pinned),
      tags,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.notes.set(id, detail);
    if (tags.length > 0) {
      const optIds = this.ensureTagOptions(tags);
      this.propertyValues.set(`${id}:${SYS_PROP_TAGS_ID}`, {
        note_id: id,
        property_id: SYS_PROP_TAGS_ID,
        value_type: 'multi_select',
        value_json: JSON.stringify(optIds),
        updated_at: now,
        deleted_at: null,
      });
    }
    return structuredClone(detail);
  }

  async patchNote(id: string, input: PatchNoteInput): Promise<NoteDetail> {
    this.patchCalls.push({ id, input: structuredClone(input) });
    const existing = this.notes.get(id);
    if (!existing) throw new Error('Note not found');
    const now = Date.now() + ++this.seq;
    const next: NoteDetail = { ...existing, updated_at: now };
    if (input.title !== undefined) next.title = input.title;
    if (input.content_json !== undefined) next.content_json = input.content_json;
    if (input.plain_text !== undefined) next.plain_text = input.plain_text;
    if (input.excerpt !== undefined) next.excerpt = input.excerpt;
    if (input.cover_blob_hash !== undefined) next.cover_blob_hash = input.cover_blob_hash;
    if (input.pinned !== undefined) next.pinned = input.pinned;
    if (input.set_placement) {
      next.folder_id = input.database_id ? null : input.folder_id ?? null;
      next.database_id = input.database_id ?? null;
    }
    if (input.tags !== undefined) {
      next.tags = input.tags;
      const optIds = this.ensureTagOptions(input.tags);
      this.propertyValues.set(`${id}:${SYS_PROP_TAGS_ID}`, {
        note_id: id,
        property_id: SYS_PROP_TAGS_ID,
        value_type: 'multi_select',
        value_json: JSON.stringify(optIds),
        updated_at: now,
        deleted_at: null,
      });
    }
    this.notes.set(id, next);
    return structuredClone(next);
  }

  async appendNote(id: string, content: string): Promise<NoteDetail> {
    const existing = this.notes.get(id);
    if (!existing) throw new Error('Note not found');
    const nextPlain = existing.plain_text ? `${existing.plain_text}\n${content}` : content;
    return this.patchNote(id, { plain_text: nextPlain, excerpt: nextPlain.slice(0, 200) });
  }

  async deleteNote(id: string, permanent = false): Promise<void> {
    if (permanent) {
      this.notes.delete(id);
      return;
    }
    const existing = this.notes.get(id);
    if (existing) {
      existing.deleted_at = Date.now();
    }
  }

  async restoreNote(id: string): Promise<NoteDetail | void> {
    const existing = this.notes.get(id);
    if (existing) {
      existing.deleted_at = null;
      return structuredClone(existing);
    }
  }

  async createFolder(input: CreateFolderInput): Promise<FolderRecord> {
    const now = Date.now() + this.seq;
    const folder: FolderRecord = {
      id: this.nextId('folder'),
      parent_id: input.parent_id ?? null,
      name: input.name,
      icon: input.icon ?? '',
      sort_order: input.sort_order ?? `a${this.seq}`,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.folders.push(folder);
    return { ...folder };
  }

  async patchFolder(id: string, input: PatchFolderInput): Promise<FolderRecord> {
    const f = this.folders.find((x) => x.id === id);
    if (!f) throw new Error('Folder not found');
    if (input.name !== undefined) f.name = input.name;
    if (input.icon !== undefined) f.icon = input.icon;
    if (input.set_parent) f.parent_id = input.parent_id ?? null;
    if (input.sort_order !== undefined) f.sort_order = input.sort_order;
    f.updated_at = Date.now();
    return { ...f };
  }

  async deleteFolder(id: string): Promise<void> {
    const f = this.folders.find((x) => x.id === id);
    if (f) f.deleted_at = Date.now();
  }

  async restoreFolder(id: string): Promise<FolderRecord | void> {
    const f = this.folders.find((x) => x.id === id);
    if (f) {
      f.deleted_at = null;
      return { ...f };
    }
  }

  async enableDatabase(): Promise<DatabaseRecord> {
    let db = this.databases.find((d) => d.id === SYS_DEFAULT_DATABASE_ID);
    if (db) {
      db.deleted_at = null;
      db.updated_at = Date.now();
      return { ...db };
    }
    const now = Date.now();
    db = {
      id: SYS_DEFAULT_DATABASE_ID,
      name: SYS_DEFAULT_DATABASE_NAME,
      icon: '',
      description: '',
      sort_order: 'a0',
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.databases.push(db);
    return { ...db };
  }

  async patchDatabase(input: { name?: string; icon?: string; description?: string }): Promise<DatabaseRecord> {
    const db = this.databases.find((d) => d.id === SYS_DEFAULT_DATABASE_ID);
    if (!db) throw new Error('Database not enabled');
    if (input.name !== undefined) db.name = input.name;
    if (input.icon !== undefined) db.icon = input.icon;
    if (input.description !== undefined) db.description = input.description;
    db.updated_at = Date.now();
    return { ...db };
  }

  async deleteDatabase(): Promise<void> {
    const db = this.databases.find((d) => d.id === SYS_DEFAULT_DATABASE_ID);
    if (db) db.deleted_at = Date.now();
  }

  async createProperty(input: CreatePropertyInput): Promise<PropertyDefinitionRecord> {
    const now = Date.now();
    const def: PropertyDefinitionRecord = {
      id: this.nextId('prop'),
      database_id: input.database_id,
      name: input.name,
      type: input.type,
      config_json: input.config_json ?? JSON.stringify(input.config ?? {}),
      sort_order: input.sort_order ?? `a${this.seq}`,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.propertyDefinitions.push(def);
    return { ...def };
  }

  async patchProperty(id: string, input: PatchPropertyInput): Promise<PropertyDefinitionRecord> {
    const p = this.propertyDefinitions.find((x) => x.id === id);
    if (!p) throw new Error('Property not found');
    if (input.name !== undefined) p.name = input.name;
    if (input.config_json !== undefined) p.config_json = input.config_json;
    else if (input.config !== undefined) p.config_json = JSON.stringify(input.config);
    p.updated_at = Date.now();
    return { ...p };
  }

  async deleteProperty(id: string): Promise<void> {
    const p = this.propertyDefinitions.find((x) => x.id === id);
    if (p) p.deleted_at = Date.now();
  }

  async setNoteProperty(
    noteId: string,
    propId: string,
    valueType: PropertyType,
    valueJson: string,
  ): Promise<NotePropertyValueRecord> {
    const rec: NotePropertyValueRecord = {
      note_id: noteId,
      property_id: propId,
      value_type: valueType,
      value_json: valueJson,
      updated_at: Date.now(),
      deleted_at: null,
    };
    this.propertyValues.set(`${noteId}:${propId}`, rec);
    return { ...rec };
  }

  async deleteNoteProperty(noteId: string, propId: string): Promise<void> {
    this.propertyValues.delete(`${noteId}:${propId}`);
  }

  async createView(input: CreateViewInput): Promise<ViewRecord> {
    const now = Date.now();
    const v: ViewRecord = {
      id: this.nextId('view'),
      database_id: input.database_id,
      name: input.name,
      view_type: input.view_type,
      filter_json: JSON.stringify(input.filter ?? {}),
      sort_json: JSON.stringify(input.sort ?? []),
      visible_props_json: JSON.stringify(input.visible_props ?? []),
      sort_order: input.sort_order ?? `a${this.seq}`,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.views.push(v);
    return { ...v };
  }

  async patchView(id: string, input: PatchViewInput): Promise<ViewRecord> {
    const v = this.views.find((x) => x.id === id);
    if (!v) throw new Error('View not found');
    if (input.name !== undefined) v.name = input.name;
    if (input.view_type !== undefined) v.view_type = input.view_type;
    if (input.filter !== undefined) v.filter_json = JSON.stringify(input.filter);
    if (input.sort !== undefined) v.sort_json = JSON.stringify(input.sort);
    v.updated_at = Date.now();
    return { ...v };
  }

  async deleteView(id: string): Promise<void> {
    const v = this.views.find((x) => x.id === id);
    if (v) v.deleted_at = Date.now();
  }

  async listTemplates(scope?: TemplateScope): Promise<TemplateRecord[]> {
    return this.templates
      .filter((t) => {
        if (t.deleted_at !== null) return false;
        if (!scope || scope === 'any') return true;
        return t.scope === scope || t.scope === 'any';
      })
      .map((t) => structuredClone(t));
  }

  async getTemplate(id: string): Promise<TemplateRecord> {
    const tpl = this.templates.find((t) => t.id === id && t.deleted_at === null);
    if (!tpl) throw new Error('Template not found');
    return structuredClone(tpl);
  }

  async createTemplate(input: CreateTemplateInput): Promise<TemplateRecord> {
    const now = Date.now() + ++this.seq;
    const tpl: TemplateRecord = {
      id: this.nextId('tpl'),
      name: input.name,
      icon: input.icon ?? '',
      description: input.description ?? '',
      scope: input.scope ?? 'any',
      title_pattern: input.title_pattern ?? '',
      content_json:
        (input.content_json as Record<string, unknown> | undefined) ??
        (input.content
          ? { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: input.content }] }] }
          : { type: 'doc', content: [{ type: 'paragraph' }] }),
      tags: [...(input.tags ?? [])],
      properties: structuredClone(input.properties ?? {}),
      sort_order: input.sort_order ?? `a${this.seq}`,
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.templates.push(tpl);
    return structuredClone(tpl);
  }

  async saveNoteAsTemplate(input: SaveNoteAsTemplateInput): Promise<TemplateRecord> {
    const src = this.notes.get(input.from_note_id);
    if (!src) throw new Error('Note not found');
    const props: Record<string, TemplatePropertyDraft> = {};
    for (const pv of this.propertyValues.values()) {
      if (pv.note_id === src.id && pv.property_id !== SYS_PROP_TAGS_ID && pv.deleted_at === null) {
        props[pv.property_id] = { value_type: pv.value_type, value_json: pv.value_json };
      }
    }
    return this.createTemplate({
      name: input.name || src.title || '未命名模板',
      icon: input.icon ?? '📝',
      description: input.description ?? '',
      scope: input.scope ?? 'any',
      title_pattern: input.title_pattern ?? src.title,
      content_json: (src.content_json as Record<string, unknown>) ?? {
        type: 'doc',
        content: [{ type: 'paragraph' }],
      },
      tags: [...src.tags],
      properties: props,
    });
  }

  async updateTemplate(id: string, input: PatchTemplateInput): Promise<TemplateRecord> {
    const tpl = this.templates.find((t) => t.id === id);
    if (!tpl) throw new Error('Template not found');
    if (input.name !== undefined) tpl.name = input.name;
    if (input.icon !== undefined) tpl.icon = input.icon;
    if (input.description !== undefined) tpl.description = input.description;
    if (input.scope !== undefined) tpl.scope = input.scope;
    if (input.title_pattern !== undefined) tpl.title_pattern = input.title_pattern;
    if (input.content_json !== undefined && input.content_json) {
      tpl.content_json = structuredClone(input.content_json as Record<string, unknown>);
    }
    if (input.tags !== undefined) tpl.tags = [...input.tags];
    if (input.properties !== undefined) tpl.properties = structuredClone(input.properties);
    if (input.sort_order !== undefined) tpl.sort_order = input.sort_order;
    tpl.updated_at = Date.now() + ++this.seq;
    return structuredClone(tpl);
  }

  async deleteTemplate(id: string): Promise<void> {
    const tpl = this.templates.find((t) => t.id === id);
    if (tpl) tpl.deleted_at = Date.now();
  }

  async instantiateTemplate(id: string, input: InstantiateTemplateInput): Promise<NoteDetail> {
    this.instantiateCalls.push({ id, input: structuredClone(input) });
    const tpl = this.templates.find((t) => t.id === id && t.deleted_at === null);
    if (!tpl) throw new Error('Template not found');

    if (input.target === 'database') {
      await this.enableDatabase();
    }

    const replaceVars = (str: string) =>
      str
        .replace(/\{\{date\}\}/g, '2026-11-27')
        .replace(/\{\{time\}\}/g, '10:30')
        .replace(/\{\{datetime\}\}/g, '2026-11-27 10:30')
        .replace(/\{\{weekday\}\}/g, '周五');

    const title = input.title ?? replaceVars(tpl.title_pattern || tpl.name);
    const mergedTags = Array.from(new Set([...tpl.tags, ...(input.extra_tags ?? [])]));
    const created = await this.createNote({
      title,
      content_json: structuredClone(tpl.content_json) as NoteDetail['content_json'],
      folder_id: input.target === 'database' ? null : input.folder_id ?? null,
      database_id: input.target === 'database' ? SYS_DEFAULT_DATABASE_ID : null,
      tags: mergedTags,
    });

    const mergedProps: Record<string, TemplatePropertyDraft> = {
      ...tpl.properties,
      ...(input.extra_properties ?? {}),
    };
    for (const [propId, draft] of Object.entries(mergedProps)) {
      await this.setNoteProperty(created.id, propId, draft.value_type, draft.value_json);
    }

    return this.getNote(created.id);
  }

  async listWhiteboards(opts: ListWhiteboardsOptions = {}): Promise<WhiteboardSummary[]> {
    return Array.from(this.whiteboards.values())
      .filter((wb) => (opts.includeDeleted ? true : wb.deleted_at === null))
      .filter((wb) => (opts.includeEmbedded ? true : !wb.is_embedded))
      .map(({ scene_json: _sj, ...summary }) => ({ ...summary }));
  }

  async getWhiteboard(id: string): Promise<WhiteboardRecord> {
    const wb = this.whiteboards.get(id);
    if (!wb) throw new Error('Whiteboard not found');
    return structuredClone(wb);
  }

  private extractAttachedNoteIds(scene: Record<string, unknown>): string[] {
    const elements = scene.elements;
    if (!Array.isArray(elements)) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const rawEl of elements) {
      if (!rawEl || typeof rawEl !== 'object') continue;
      const el = rawEl as Record<string, unknown>;
      if (el.type === 'noteCard' && typeof el.noteId === 'string') {
        const id = el.noteId.trim();
        if (id && !seen.has(id)) {
          seen.add(id);
          out.push(id);
        }
      }
    }
    return out;
  }

  async createWhiteboard(input: CreateWhiteboardInput = {}): Promise<WhiteboardRecord> {
    const now = Date.now() + ++this.seq;
    const id = this.nextId('wb');
    const scene =
      input.scene_json ?? { version: 1, viewport: { x: 0, y: 0, zoom: 1 }, elements: [] };
    const elementCount = Array.isArray(scene.elements) ? scene.elements.length : 0;
    const rec: WhiteboardRecord = {
      id,
      folder_id: input.folder_id ?? null,
      title: input.title ?? '未命名白板',
      scene_json: structuredClone(scene),
      thumbnail_svg: input.thumbnail_svg ?? '',
      pinned: input.pinned ?? false,
      is_embedded: input.is_embedded ?? false,
      element_count: elementCount,
      attached_note_ids: this.extractAttachedNoteIds(scene),
      created_at: now,
      updated_at: now,
      deleted_at: null,
    };
    this.whiteboards.set(id, rec);
    return structuredClone(rec);
  }

  async patchWhiteboard(id: string, input: PatchWhiteboardInput): Promise<WhiteboardRecord> {
    const wb = this.whiteboards.get(id);
    if (!wb) throw new Error('Whiteboard not found');
    if (input.title !== undefined) wb.title = input.title;
    if (input.folder_id !== undefined) wb.folder_id = input.folder_id;
    if (input.scene_json !== undefined) {
      wb.scene_json = structuredClone(input.scene_json);
      wb.element_count = Array.isArray(input.scene_json.elements)
        ? input.scene_json.elements.length
        : 0;
      wb.attached_note_ids = this.extractAttachedNoteIds(input.scene_json);
    }
    if (input.thumbnail_svg !== undefined) wb.thumbnail_svg = input.thumbnail_svg;
    if (input.pinned !== undefined) wb.pinned = input.pinned;
    if (input.is_embedded !== undefined) wb.is_embedded = input.is_embedded;
    wb.updated_at = Date.now() + ++this.seq;
    return structuredClone(wb);
  }

  async deleteWhiteboard(id: string, permanent = false): Promise<WhiteboardRecord | void> {
    const wb = this.whiteboards.get(id);
    if (!wb) return;
    if (permanent) {
      this.whiteboards.delete(id);
      return;
    }
    wb.deleted_at = Date.now() + ++this.seq;
    return structuredClone(wb);
  }

  async restoreWhiteboard(id: string): Promise<WhiteboardRecord> {
    const wb = this.whiteboards.get(id);
    if (!wb) throw new Error('Whiteboard not found');
    wb.deleted_at = null;
    wb.updated_at = Date.now() + ++this.seq;
    return structuredClone(wb);
  }

  async searchNotes(q: string): Promise<SearchResult[]> {
    const lower = q.trim().toLowerCase();
    return Array.from(this.notes.values())
      .filter(
        (n) =>
          n.deleted_at === null &&
          (n.title.toLowerCase().includes(lower) || n.plain_text.toLowerCase().includes(lower)),
      )
      .map((n) => ({
        id: n.id,
        title: n.title,
        excerpt: n.excerpt,
        snippet: n.plain_text.slice(0, 120),
        folder_id: n.folder_id,
        database_id: n.database_id,
        tags: n.tags,
        updated_at: n.updated_at,
      }));
  }

  async uploadBlob(): Promise<UploadedBlobResponse> {
    const sha256 = 'a'.repeat(64);
    return {
      sha256,
      url: `/api/v1/blobs/${sha256}`,
      mime_type: 'image/png',
      size_bytes: 128,
    };
  }

  async fetchExternalImage(url: string): Promise<UploadedBlobInfo> {
    this.fetchExternalImageCalls.push(url);
    const sha256 = 'b'.repeat(64);
    return {
      sha256,
      objectUrl: `${this.baseUrl}/api/v1/blobs/${sha256}`,
      mimeType: 'image/png',
      sizeBytes: 256,
      width: 640,
      height: 480,
    };
  }

  async importMarkdown(input: ImportMarkdownInput): Promise<ImportResult> {
    this.importMarkdownCalls.push(input);
    const noteIds: string[] = [];
    for (const file of input.files) {
      const title = file.path.replace(/\.md$/i, '').split('/').pop() || '导入笔记';
      const created = await this.createNote({
        title,
        content: file.content,
        folder_id: input.folder_id ?? null,
      });
      noteIds.push(created.id);
    }
    return {
      folders_created: 1,
      notes_created: noteIds.length,
      blobs_created: 0,
      links_resolved: 2,
      note_ids: noteIds,
    };
  }

  async importZip(file: File | Blob, folderId?: string | null): Promise<ImportResult> {
    const filename = file instanceof File ? file.name : 'upload.zip';
    this.importZipCalls.push({ filename, folderId });
    const created = await this.createNote({
      title: 'Vault 首页',
      content: '来自 Obsidian 压缩包',
      folder_id: folderId ?? null,
    });
    return {
      folders_created: 2,
      notes_created: 3,
      blobs_created: 4,
      links_resolved: 5,
      note_ids: [created.id],
    };
  }

  getBlobUrl(sha256: string, opts?: { thumb?: 'w400' | 'w800' }): string {
    return `${this.baseUrl}/api/v1/blobs/${sha256}${opts?.thumb ? `?thumb=${opts.thumb}` : ''}`;
  }

  exportZipUrl(includeTrash = false): string {
    return `${this.baseUrl}/api/v1/export/zip${includeTrash ? '?include_trash=true' : ''}`;
  }

  exportNoteMarkdownUrl(id: string): string {
    return `${this.baseUrl}/api/v1/notes/${id}/export/md`;
  }

  subscribeEvents(onChange: (event: ServerChangeEvent) => void): () => void {
    this.listeners.add(onChange);
    return () => this.listeners.delete(onChange);
  }
}

function pasteTextIntoEditor(container: HTMLElement, text: string): void {
  const pm = container.querySelector<HTMLElement>('.mote-prosemirror[contenteditable="true"]');
  if (!pm) throw new Error('ProseMirror element not found');
  const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent;
  Object.defineProperty(pasteEvent, 'clipboardData', {
    value: {
      getData: (type: string) => (type === 'text/plain' ? text : ''),
      types: ['text/plain'],
      files: [],
      items: [],
    },
  });
  pm.dispatchEvent(pasteEvent);
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.localStorage.clear();
});

describe('Mote Quiet.md Desktop App', () => {
  it('removes independent Inbox page and renders Home with FolderStackCards, 5:6 PaperCards, and stealth filter', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '设计灵感' });
    await api.createNote({
      title: '文件夹内文档',
      content: '在文件夹内的正文预览',
      folder_id: folder.id,
    });
    const rootNote = await api.createNote({
      title: '静谧美学白纸',
      content: '这是首页的 5:6 缩略白纸卡片内容',
      tags: ['静谧'],
    });

    render(<App api={api} />);

    // Home view renders cleanly; NO independent Inbox ("随手记") entry, NO SyncIndicator, NO Database
    await screen.findByTestId('documents-home-view');
    expect(screen.queryByTestId('nav-inbox')).toBeNull();
    expect(screen.queryByText('随手记')).toBeNull();
    expect(screen.queryByTestId('sync-indicator-btn')).toBeNull();
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();

    // Renders "一叠纸" folder stack card AND 5:6 paper document card
    const folderCard = await screen.findByTestId(`folder-stack-card-${folder.id}`);
    const paperCard = await screen.findByTestId(`note-paper-card-${rootNote.id}`);
    expect(folderCard.textContent).toContain('设计灵感');
    expect(paperCard.querySelector('.aspect-\\[5\\/6\\]')).not.toBeNull();
    expect(paperCard.textContent).toContain('静谧美学白纸');

    // Stealth filter bar is completely hidden when 0 conditions
    expect(screen.queryByTestId('active-filter-bar')).toBeNull();

    // Toggle [⊞ 卡片 | ≡ 列表] seamlessly
    fireEvent.click(screen.getByTestId('view-mode-list'));
    await screen.findByTestId('documents-list-view');
    expect(screen.getByTestId('note-list').textContent).toContain('静谧美学白纸');
  });

  it('shows unified folder + document tree in sidebar where clicking a note opens white paper in 1 click', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '产品规划' });
    const nestedNote = await api.createNote({
      title: 'Q4 路线图',
      content: '路线图正文内容',
      folder_id: folder.id,
    });

    render(<App api={api} />);

    // Expand folder in sidebar tree -> nested note appears directly inside tree
    const toggleBtn = await screen.findByTestId(`folder-toggle-${folder.id}`);
    fireEvent.click(toggleBtn);

    const sidebarNoteBtn = await screen.findByTestId(`sidebar-note-${nestedNote.id}`);
    expect(sidebarNoteBtn.textContent).toContain('Q4 路线图');

    // 1-click opens white paper NoteCanvas directly (no 3-hop indirection)
    fireEvent.click(sidebarNoteBtn);
    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('Q4 路线图');
    await waitFor(() => {
      expect(screen.getByTestId('note-canvas').textContent).toContain('路线图正文内容');
    });
  });

  it('supports zero-pressure blank writing (+ / Cmd+N) with auto-derived display title and debounced save', async () => {
    const api = new MockMoteApi();
    const { container } = render(<App api={api} />);

    await screen.findByTestId('documents-home-view');

    // Click '+' in sidebar -> immediately opens blank white paper without modal
    fireEvent.click(screen.getByTestId('sidebar-new-note-btn'));
    const canvas = await screen.findByTestId('note-canvas');

    await waitFor(() => {
      expect(canvas.querySelector('.mote-prosemirror[contenteditable="true"]')).not.toBeNull();
    });

    // Type body directly WITHOUT setting an explicit title
    act(() => {
      pasteTextIntoEditor(container, '灵感首行自动成为展示标题');
    });

    // After debounced PATCH, sidebar automatically derives display title from first line
    await waitFor(
      () => {
        const sidebar = screen.getByTestId('sidebar');
        expect(sidebar.textContent).toContain('灵感首行自动成为展示标题');
      },
      { timeout: 2500 },
    );
  });

  it('supports /?quicknote=1 minimal floating window mode without sidebar', async () => {
    const api = new MockMoteApi();
    render(<App api={api} initialSearch="?quicknote=1&desktop=1" />);

    await screen.findByTestId('quicknote-window');
    // Sidebar is completely absent
    expect(screen.queryByTestId('sidebar')).toBeNull();

    // Minimal topbar with only 新建 / 完成
    const topbar = await screen.findByTestId('quicknote-topbar');
    expect(within(topbar).getByTestId('quicknote-new-btn')).toBeTruthy();
    expect(within(topbar).getByTestId('quicknote-done-btn')).toBeTruthy();

    // Blank note was auto-created immediately and never shows MobileQuickBar on narrow desktop
    await waitFor(() => {
      expect(api.notes.size).toBe(1);
    });
    expect(screen.queryByRole('toolbar', { name: '移动端快捷编辑栏' })).toBeNull();

    // Clicking 新建 creates another fresh quick note
    fireEvent.click(screen.getByTestId('quicknote-new-btn'));
    await waitFor(() => {
      expect(api.notes.size).toBe(2);
    });
  });

  it('derives first line as title and shows subsequent lines (not 空白纸页) on untitled multi-line paper cards', async () => {
    const api = new MockMoteApi();
    const untitled = await api.createNote({
      title: '',
      content: '这是一行无标题的随手记录\n第二行补充说明，无需填写标题也能优雅展示',
    });

    render(<App api={api} />);

    const card = await screen.findByTestId(`note-paper-card-${untitled.id}`);
    expect(card.textContent).toContain('这是一行无标题的随手记录');
    expect(card.textContent).toContain('第二行补充说明');
    expect(card.textContent).not.toContain('空白纸页');

    const sidebarNote = await screen.findByTestId(`sidebar-note-${untitled.id}`);
    expect(sidebarNote.textContent).toBe('这是一行无标题的随手记录');
  });

  it('enters true Focus Mode via Cmd+. (hiding sidebar and topbar) and exits via Esc', async () => {
    const api = new MockMoteApi();
    const note = await api.createNote({ title: '沉浸写作', content: '心无旁骛' });

    render(<App api={api} />);

    fireEvent.click(await screen.findByTestId(`note-paper-card-${note.id}`));
    await screen.findByTestId('note-canvas-topbar');
    expect(screen.getByTestId('sidebar')).toBeTruthy();

    // Press Cmd+. -> enters Focus Mode
    fireEvent.keyDown(window, { key: '.', metaKey: true });

    await waitFor(() => {
      expect(screen.queryByTestId('sidebar')).toBeNull();
      expect(screen.queryByTestId('note-canvas-topbar')).toBeNull();
      expect(screen.getByTestId('note-canvas').getAttribute('data-focus-mode')).toBe('true');
      expect(screen.getByTestId('exit-focus-pill')).toBeTruthy();
    });

    // Press Esc -> exits Focus Mode and restores Sidebar + Topbar
    fireEvent.keyDown(window, { key: 'Escape' });

    await waitFor(() => {
      expect(screen.getByTestId('sidebar')).toBeTruthy();
      expect(screen.getByTestId('note-canvas-topbar')).toBeTruthy();
      expect(screen.getByTestId('note-canvas').getAttribute('data-focus-mode')).toBe('false');
    });
  });

  it('keeps Settings slim (zero sync tab) and toggles invisible single Database on demand', async () => {
    const api = new MockMoteApi();
    render(<App api={api} />);

    await screen.findByTestId('documents-home-view');
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();

    // Open Settings -> ZERO Sync tab, 3 clean tabs (外观与排版 / 数据表 / 本地数据与导出)
    fireEvent.click(screen.getByTestId('nav-settings'));
    const modal = await screen.findByTestId('settings-modal');
    expect(within(modal).queryByText('多端同步')).toBeNull();
    expect(within(modal).getByText('外观与排版')).toBeTruthy();
    expect(within(modal).getByText('数据表')).toBeTruthy();
    expect(within(modal).getByText('本地数据与导出')).toBeTruthy();

    // Switch typography to Craft and verify documentElement dataset updates
    fireEvent.click(within(modal).getByTestId('typography-craft'));
    expect(document.documentElement.dataset.typography).toBe('craft');

    // Switch to 数据表 tab and enable the single optional Database
    fireEvent.click(within(modal).getByText('数据表'));
    fireEvent.click(await within(modal).findByTestId('settings-enable-db-btn'));

    // Single Database appears in sidebar
    await screen.findByTestId('sidebar-database-section');
    expect(api.databases).toHaveLength(1);
    expect(api.databases[0]?.id).toBe(SYS_DEFAULT_DATABASE_ID);

    // Hide database again -> disappears from sidebar
    fireEvent.click(await within(modal).findByTestId('settings-hide-db-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('sidebar-database-section')).toBeNull();
    });
  });

  it('refreshes live on SSE /api/v1/events from CLI/MCP and searches via Cmd+K', async () => {
    const api = new MockMoteApi();
    render(<App api={api} />);

    await screen.findByTestId('documents-home-view');

    // External CLI / MCP creates a note and server broadcasts SSE event
    const cliNote = await api.createNote({
      title: '来自 CLI 的架构备忘',
      content: '本地服务端与原生桌面端解耦',
    });
    act(() => {
      api.emitEvent({ entity: 'note', id: cliNote.id, action: 'upsert' });
    });

    // Main window refreshes automatically within milliseconds
    await screen.findByTestId(`note-paper-card-${cliNote.id}`);

    // Cmd+K search finds the note and opens it in NoteCanvas
    fireEvent.keyDown(window, { key: 'k', metaKey: true });
    const searchInput = await screen.findByTestId('search-modal-input');
    fireEvent.change(searchInput, { target: { value: '架构备忘' } });

    const hit = await screen.findByTestId(`search-hit-${cliNote.id}`);
    fireEvent.click(hit);

    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('来自 CLI 的架构备忘');
  });

  it('safely deletes a folder without deleting notes and restores it explicitly from Trash', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '阅读书架' });
    const note = await api.createNote({
      title: '数据密集型应用系统设计',
      content: '核心章节摘要',
      folder_id: folder.id,
    });

    render(<App api={api} />);

    // Open folder menu in sidebar and confirm safe delete
    const menuBtn = await screen.findByLabelText('阅读书架 目录操作');
    fireEvent.click(menuBtn);
    fireEvent.click(await screen.findByText('删除目录'));

    const confirmDialog = await screen.findByRole('dialog', { name: '确认删除目录' });
    expect(confirmDialog.textContent).toContain('仅删除目录本身');
    fireEvent.click(screen.getByTestId('confirm-delete-folder-btn'));

    // Internal note falls back safely to Home (not deleted)
    await screen.findByTestId(`note-paper-card-${note.id}`);
    expect(api.notes.get(note.id)?.deleted_at).toBeNull();

    // Navigate to Trash and restore the folder
    fireEvent.click(screen.getByTestId('nav-trash'));
    const restoreBtn = await screen.findByText('还原目录');
    fireEvent.click(restoreBtn);

    await waitFor(() => {
      const restored = api.folders.find((f) => f.id === folder.id);
      expect(restored?.deleted_at).toBeNull();
    });
  });

  it('filters Home notes across folders when stealth filter bar is opened', async () => {
    const api = new MockMoteApi();
    await api.createNote({ title: '高优先级项目', content: '推进中', tags: ['核心'], pinned: true });
    await api.createNote({ title: '日常随想', content: '轻松记录' });

    render(<App api={api} />);

    await screen.findByTestId('documents-home-view');
    expect(screen.queryByTestId('active-filter-bar')).toBeNull();

    // Open stealth filter and add default condition (#标签 = 核心)
    fireEvent.click(screen.getByTestId('filter-toggle-btn'));
    await screen.findByTestId('active-filter-bar');
    fireEvent.click(screen.getByTestId('add-filter-condition-btn'));

    await waitFor(() => {
      const grid = screen.getByTestId('documents-card-grid');
      expect(grid.textContent).toContain('高优先级项目');
      expect(grid.textContent).not.toContain('日常随想');
    });
  });

  it('creates a normal note from template dropdown on Home/Folder and respects template scope', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '产品周会' });
    const noteTpl = await api.createTemplate({
      name: '会议纪要',
      icon: '📝',
      description: '议程与待办模板',
      scope: 'any',
      title_pattern: '{{date}} 会议纪要',
      content: '会议核心议题',
      tags: ['会议'],
    });
    const dbOnlyTpl = await api.createTemplate({
      name: '仅数据表任务',
      icon: '📋',
      scope: 'database',
      title_pattern: '任务条目',
    });

    render(<App api={api} />);

    // Enter folder first
    fireEvent.click(await screen.findByTestId(`folder-stack-card-${folder.id}`));

    // Open template dropdown beside + 写新文档
    fireEvent.click(await screen.findByTestId('new-note-template-menu-btn'));
    const dropdown = await screen.findByTestId('home-template-dropdown');
    expect(within(dropdown).getByText('空白文档')).toBeTruthy();
    expect(within(dropdown).getByTestId(`home-template-item-${noteTpl.id}`)).toBeTruthy();
    expect(within(dropdown).queryByTestId(`home-template-item-${dbOnlyTpl.id}`)).toBeNull();

    // Instantiate note template inside current folder
    fireEvent.click(within(dropdown).getByTestId(`home-template-item-${noteTpl.id}`));

    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('2026-11-27 会议纪要');
    expect(api.instantiateCalls).toHaveLength(1);
    expect(api.instantiateCalls[0]).toEqual({
      id: noteTpl.id,
      input: {
        target: 'note',
        folder_id: folder.id,
        title: undefined,
        extra_tags: undefined,
        extra_properties: undefined,
      },
    });
    // Created note lives inside the folder with template tag applied
    const createdNote = Array.from(api.notes.values())[0];
    expect(createdNote?.folder_id).toBe(folder.id);
    expect(createdNote?.tags).toContain('会议');
  });

  it('creates a database note from DatabaseView template dropdown with active view filter pre-fill', async () => {
    const api = new MockMoteApi();
    await api.enableDatabase();
    const statusProp = await api.createProperty({
      database_id: SYS_DEFAULT_DATABASE_ID,
      name: '状态',
      type: 'select',
      config: {
        options: {
          opt_doing: { id: 'opt_doing', label: '进行中', color: 'blue', order: 'a0' },
          opt_done: { id: 'opt_done', label: '已完成', color: 'emerald', order: 'a1' },
        },
      },
    });
    const savedView = await api.createView({
      database_id: SYS_DEFAULT_DATABASE_ID,
      name: '进行中视图',
      view_type: 'table',
      filter: {
        scope: { kind: 'database', id: SYS_DEFAULT_DATABASE_ID },
        conditions: [{ field: statusProp.id, op: 'eq', value: 'opt_doing' }],
      },
      sort: [],
    });
    const dbTpl = await api.createTemplate({
      name: '需求卡片',
      icon: '📐',
      scope: 'database',
      title_pattern: '{{date}} 需求评审',
    });
    const noteOnlyTpl = await api.createTemplate({
      name: '纯普通随记',
      icon: '✍️',
      scope: 'note',
      title_pattern: '随记',
    });

    render(<App api={api} />);

    // Open saved filtered database view from sidebar
    fireEvent.click(await screen.findByText('进行中视图'));
    await screen.findByTestId('database-view');

    // Open template dropdown beside + 新建
    fireEvent.click(screen.getByTestId('db-template-menu-btn'));
    const dropdown = await screen.findByTestId('db-template-dropdown');
    expect(within(dropdown).getByTestId(`db-template-item-${dbTpl.id}`)).toBeTruthy();
    expect(within(dropdown).queryByTestId(`db-template-item-${noteOnlyTpl.id}`)).toBeNull();

    // Instantiate from template -> must pass target: 'database' and prefilled extra_properties
    fireEvent.click(within(dropdown).getByTestId(`db-template-item-${dbTpl.id}`));

    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('2026-11-27 需求评审');
    expect(api.instantiateCalls).toHaveLength(1);
    expect(api.instantiateCalls[0]?.id).toBe(dbTpl.id);
    expect(api.instantiateCalls[0]?.input.target).toBe('database');
    expect(api.instantiateCalls[0]?.input.extra_properties).toEqual({
      [statusProp.id]: {
        value_type: 'select',
        value_json: encodeScalarValue('select', 'opt_doing'),
      },
    });

    const createdNote = Array.from(api.notes.values())[0]!;
    expect(createdNote.database_id).toBe(SYS_DEFAULT_DATABASE_ID);
    expect(api.propertyValues.get(`${createdNote.id}:${statusProp.id}`)?.value_json).toBe(
      encodeScalarValue('select', 'opt_doing'),
    );
    expect(savedView.id).toBeTruthy();
  });

  it('saves an existing note as a template from NoteCanvas overflow menu', async () => {
    const api = new MockMoteApi();
    const note = await api.createNote({
      title: '季度复盘框架',
      content: '目标达成情况与下季规划',
      tags: ['复盘'],
    });

    render(<App api={api} />);

    fireEvent.click(await screen.findByTestId(`note-paper-card-${note.id}`));
    await screen.findByTestId('note-canvas-topbar');

    // Open … menu and choose 存为模板
    fireEvent.click(screen.getByTestId('canvas-more-btn'));
    fireEvent.click(await screen.findByTestId('canvas-save-as-template-btn'));

    const modal = await screen.findByTestId('save-as-template-modal');
    const nameInput = within(modal).getByTestId('save-template-name-input') as HTMLInputElement;
    expect(nameInput.value).toBe('季度复盘框架');

    fireEvent.change(nameInput, { target: { value: '季度复盘模板' } });
    fireEvent.change(within(modal).getByTestId('save-template-icon-input'), {
      target: { value: '🎯' },
    });
    fireEvent.change(within(modal).getByTestId('save-template-desc-input'), {
      target: { value: '用于每季度复盘' },
    });
    fireEvent.click(within(modal).getByTestId('save-template-scope-note'));
    fireEvent.click(within(modal).getByTestId('save-template-submit-btn'));

    await waitFor(() => {
      expect(screen.queryByTestId('save-as-template-modal')).toBeNull();
      expect(api.templates).toHaveLength(1);
    });
    expect(api.templates[0]?.name).toBe('季度复盘模板');
    expect(api.templates[0]?.icon).toBe('🎯');
    expect(api.templates[0]?.description).toBe('用于每季度复盘');
    expect(api.templates[0]?.scope).toBe('note');
    expect(api.templates[0]?.tags).toEqual(['复盘']);
  });

  it('manages templates in TemplatesView (create, edit with variables/tags/body, instantiate to database, and delete)', async () => {
    const api = new MockMoteApi();
    const { container } = render(<App api={api} />);

    await screen.findByTestId('documents-home-view');
    expect(screen.queryByTestId('sidebar-database-section')).toBeNull();

    // Open Templates view from sidebar entry right above Trash
    fireEvent.click(screen.getByTestId('nav-templates'));
    await screen.findByTestId('templates-view');

    // Create a new template -> immediately opens template editor
    fireEvent.click(screen.getByTestId('new-template-btn'));
    await screen.findByTestId('template-editor-view');

    // Edit name, insert {{date}} variable chip, add default tag, edit body in NoteEditor
    fireEvent.change(screen.getByTestId('template-name-input'), {
      target: { value: '技术方案模板' },
    });
    fireEvent.click(screen.getByTestId('insert-var-date'));
    const patternInput = screen.getByTestId('template-title-pattern-input') as HTMLInputElement;
    expect(patternInput.value).toContain('{{date}}');
    fireEvent.change(patternInput, { target: { value: '{{date}} 技术方案' } });

    fireEvent.click(screen.getByTestId('template-add-tag-btn'));
    const tagInput = await screen.findByTestId('template-tag-input');
    fireEvent.change(tagInput, { target: { value: '架构' } });
    fireEvent.keyDown(tagInput, { key: 'Enter' });

    await waitFor(() => {
      expect(container.querySelector('.mote-prosemirror[contenteditable="true"]')).not.toBeNull();
    });
    act(() => {
      pasteTextIntoEditor(container, '背景与核心方案说明');
    });

    // Save explicitly and verify persisted
    fireEvent.click(screen.getByTestId('template-save-btn'));
    await waitFor(() => {
      expect(api.templates[0]?.name).toBe('技术方案模板');
      expect(api.templates[0]?.title_pattern).toBe('{{date}} 技术方案');
      expect(api.templates[0]?.tags).toEqual(['架构']);
    });

    // Instantiate directly into database -> auto-enables single database and opens note
    fireEvent.click(screen.getByTestId('template-editor-use-db-btn'));
    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('2026-11-27 技术方案');
    await screen.findByTestId('sidebar-database-section');

    // Return to TemplatesView library, verify card appears, then delete it
    fireEvent.click(screen.getByTestId('nav-templates'));
    const tplId = api.templates[0]!.id;
    const card = await screen.findByTestId(`template-card-${tplId}`);
    expect(card.textContent).toContain('技术方案模板');
    expect(card.textContent).toContain('{{date}}');

    fireEvent.click(screen.getByTestId(`template-card-delete-${tplId}`));
    fireEvent.click(await screen.findByTestId('confirm-delete-template-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId(`template-card-${tplId}`)).toBeNull();
    });
  });

  it('searches templates via Cmd+K and instantiates via Enter, plus refreshes on template SSE', async () => {
    const api = new MockMoteApi();
    render(<App api={api} />);

    await screen.findByTestId('documents-home-view');

    // External writer creates template and sends SSE event
    const tpl = await api.createTemplate({
      name: '读书笔记',
      icon: '📚',
      description: '摘录与感悟',
      scope: 'any',
      title_pattern: '《书名》读书笔记',
    });
    act(() => {
      api.emitEvent({ entity: 'template', id: tpl.id, action: 'upsert' });
    });

    // Open Cmd+K and search for the template
    fireEvent.keyDown(window, { key: 'k', metaKey: true });
    const searchInput = await screen.findByTestId('search-modal-input');
    fireEvent.change(searchInput, { target: { value: '读书笔记' } });

    await screen.findByTestId(`search-template-note-${tpl.id}`);
    await screen.findByTestId(`search-template-db-${tpl.id}`);

    // ArrowDown to select "使用模板「读书笔记」新建数据表笔记", then Enter
    fireEvent.keyDown(searchInput, { key: 'ArrowDown' });
    fireEvent.keyDown(searchInput, { key: 'Enter' });

    const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
    expect(titleInput.value).toBe('《书名》读书笔记');
    expect(api.instantiateCalls[0]?.input.target).toBe('database');
  });

  it('keeps BacklinksSection zero-footprint when 0 backlinks, and renders quiet collapsible backlinks + top pill with click navigation', async () => {
    const scrollIntoViewMock = vi.fn();
    const origScrollIntoView = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoViewMock;

    try {
      const api = new MockMoteApi();
      const engFolder = await api.createFolder({ name: '研发' });
      const archFolder = await api.createFolder({ name: '架构', parent_id: engFolder.id });

      const emptyNote = await api.createNote({
        title: '纯净白纸',
        content: '没有外部引用的文档',
      });
      const targetNote = await api.createNote({
        title: '存储引擎',
        content: '本地 SQLite 存储设计',
      });
      const sourceNote = await api.createNote({
        title: '设计评审',
        folder_id: archFolder.id,
        content_json: {
          type: 'doc',
          content: [
            {
              type: 'paragraph',
              content: [
                { type: 'text', text: '重点参考 ' },
                {
                  type: 'noteLink',
                  attrs: {
                    targetId: targetNote.id,
                    label: '存储引擎',
                    heading: 'WAL 机制',
                    trigger: 'wikilink',
                  },
                },
                { type: 'text', text: ' 的崩溃恢复保障。' },
              ],
            },
          ],
        },
      });

      render(<App api={api} />);

      // 1) Open note with 0 backlinks -> ZERO DOM footprint for BacklinksSection & top pill
      fireEvent.click(await screen.findByTestId(`note-paper-card-${emptyNote.id}`));
      await screen.findByTestId('canvas-title-input');
      await waitFor(() => {
        expect(screen.getByTestId('note-canvas').textContent).toContain('没有外部引用的文档');
      });
      expect(screen.queryByTestId('backlinks-section')).toBeNull();
      expect(screen.queryByTestId('note-backlinks-pill')).toBeNull();

      // 2) Navigate to targetNote -> renders subtle top pill + bottom collapsible BacklinksSection
      fireEvent.click(screen.getByTestId(`sidebar-note-${targetNote.id}`));
      const pill = await screen.findByTestId('note-backlinks-pill');
      expect(pill.textContent).toContain('1 篇反链');

      const section = await screen.findByTestId('backlinks-section');
      expect(section.textContent).toContain('反向链接 · 1');

      const card = await screen.findByTestId(`backlink-item-${sourceNote.id}`);
      expect(card.textContent).toContain('设计评审');
      expect(within(card).getByTestId('backlink-folder-path').textContent).toContain('研发/架构');
      expect(within(card).getByTestId('backlink-heading').textContent).toBe('#WAL 机制');
      expect(within(card).getByTestId('backlink-context').textContent).toContain(
        '重点参考 存储引擎#WAL 机制 的崩溃恢复保障。',
      );

      // Collapse & re-expand via top pill (smooth scroll to section)
      fireEvent.click(screen.getByTestId('backlinks-toggle-btn'));
      expect(screen.queryByTestId('backlinks-list')).toBeNull();

      fireEvent.click(pill);
      await screen.findByTestId('backlinks-list');
      await waitFor(() => {
        expect(scrollIntoViewMock).toHaveBeenCalledWith({
          behavior: 'smooth',
          block: 'start',
        });
      });

      // Clicking backlink row navigates directly to the source note
      fireEvent.click(screen.getByTestId(`backlink-item-${sourceNote.id}`));
      await waitFor(() => {
        const titleInput = screen.getByTestId('canvas-title-input') as HTMLInputElement;
        expect(titleInput.value).toBe('设计评审');
      });
    } finally {
      HTMLElement.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('flushes pending edits on noteLink click, navigates with scrollToHeading pulse, and clears stale scrollToHeading afterwards', async () => {
    const scrollIntoViewMock = vi.fn();
    const origScrollIntoView = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoViewMock;

    try {
      const api = new MockMoteApi();
      const targetNote = await api.createNote({
        title: '系统架构',
        content_json: {
          type: 'doc',
          content: [
            { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: '核心设计' }] },
            { type: 'paragraph', content: [{ type: 'text', text: '分层索引细节' }] },
          ],
        },
      });
      const thirdNote = await api.createNote({
        title: '日常记录',
        content_json: {
          type: 'doc',
          content: [
            { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: '核心设计' }] },
            { type: 'paragraph', content: [{ type: 'text', text: '不应该被旧锚点高亮' }] },
          ],
        },
      });
      const sourceNote = await api.createNote({
        title: '项目总览',
        content_json: {
          type: 'doc',
          content: [
            {
              type: 'paragraph',
              content: [
                { type: 'text', text: '参见 ' },
                {
                  type: 'noteLink',
                  attrs: {
                    targetId: targetNote.id,
                    label: '系统架构',
                    heading: '核心设计',
                    trigger: 'wikilink',
                  },
                },
              ],
            },
          ],
        },
      });

      const { container } = render(<App api={api} />);

      fireEvent.click(await screen.findByTestId(`note-paper-card-${sourceNote.id}`));
      const titleInput = (await screen.findByTestId('canvas-title-input')) as HTMLInputElement;
      expect(titleInput.value).toBe('项目总览');

      // Make an unsaved title edit (within 400ms debounce) before clicking noteLink
      fireEvent.change(titleInput, { target: { value: '项目总览 v2' } });
      expect(api.patchCalls).toHaveLength(0);

      const inlineLink = await waitFor(() => {
        const el = container.querySelector<HTMLElement>('[data-type="noteLink"]');
        expect(el).not.toBeNull();
        return el!;
      });
      fireEvent.click(inlineLink);

      // Pending edit flushed to sourceNote before/upon navigation, targetNote opened & heading highlighted
      await waitFor(() => {
        expect(api.patchCalls.some((c) => c.id === sourceNote.id && c.input.title === '项目总览 v2')).toBe(
          true,
        );
        expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('系统架构');
        const h2 = container.querySelector('.mote-prosemirror h2');
        expect(h2?.textContent).toBe('核心设计');
        expect(h2?.classList.contains('mote-heading-anchor-highlight')).toBe(true);
        expect(scrollIntoViewMock).toHaveBeenCalledWith({
          behavior: 'smooth',
          block: 'center',
        });
      });

      // Navigate to another note with the same heading -> old scrollToHeading must be cleared
      scrollIntoViewMock.mockClear();
      fireEvent.click(screen.getByTestId(`sidebar-note-${thirdNote.id}`));
      await waitFor(() => {
        expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('日常记录');
        const h2 = container.querySelector('.mote-prosemirror h2');
        expect(h2?.textContent).toBe('核心设计');
        expect(h2?.classList.contains('mote-heading-anchor-highlight')).toBe(false);
      });
      expect(scrollIntoViewMock).not.toHaveBeenCalled();
    } finally {
      HTMLElement.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('resolves unresolved noteLinks by case-insensitive same-folder match, or auto-creates in current folder/root with quiet toast', async () => {
    const api = new MockMoteApi();
    const engFolder = await api.createFolder({ name: '研发' });
    const prodFolder = await api.createFolder({ name: '产品' });
    await api.enableDatabase();

    // Create devSpec first (older), prodSpec second (newer) -> same-folder must still win!
    const devSpec = await api.createNote({
      title: 'Design Spec',
      content: '研发目录专属规范',
      folder_id: engFolder.id,
    });
    await api.createNote({
      title: 'Design Spec',
      content: '产品目录规范',
      folder_id: prodFolder.id,
    });

    const sourceNote = await api.createNote({
      title: '研发入口',
      folder_id: engFolder.id,
      content_json: {
        type: 'doc',
        content: [
          {
            type: 'paragraph',
            content: [
              {
                type: 'noteLink',
                attrs: {
                  targetId: null,
                  label: 'design spec',
                  heading: '',
                  trigger: 'wikilink',
                },
              },
              { type: 'text', text: ' · ' },
              {
                type: 'noteLink',
                attrs: {
                  targetId: null,
                  label: '全新灵感主题',
                  heading: '',
                  trigger: 'wikilink',
                },
              },
            ],
          },
        ],
      },
    });

    const dbNote = await api.createNote({
      title: '数据表任务',
      database_id: SYS_DEFAULT_DATABASE_ID,
      content_json: {
        type: 'doc',
        content: [
          {
            type: 'paragraph',
            content: [
              {
                type: 'noteLink',
                attrs: {
                  targetId: null,
                  label: '根级概念笔记',
                  heading: '',
                  trigger: 'wikilink',
                },
              },
            ],
          },
        ],
      },
    });

    const { container } = render(<App api={api} />);

    // Expand 研发 folder in sidebar and open sourceNote
    fireEvent.click(await screen.findByTestId(`folder-toggle-${engFolder.id}`));
    fireEvent.click(await screen.findByTestId(`sidebar-note-${sourceNote.id}`));

    // 1) Click unresolved `design spec` -> matches same-folder `devSpec` case-insensitively
    const firstLink = await waitFor(() => {
      const links = container.querySelectorAll<HTMLElement>('[data-type="noteLink"]');
      expect(links.length).toBe(2);
      return links[0]!;
    });
    fireEvent.click(firstLink);

    await waitFor(() => {
      expect(screen.getByTestId('note-canvas').textContent).toContain('研发目录专属规范');
      expect(screen.getByTestId('note-canvas-topbar').textContent).toContain('研发');
    });
    expect(api.notes.get(devSpec.id)?.folder_id).toBe(engFolder.id);

    // 2) Return to sourceNote and click unresolved `全新灵感主题` -> auto-creates in 研发 folder + toast
    fireEvent.click(screen.getByTestId(`sidebar-note-${sourceNote.id}`));
    const secondLink = await waitFor(() => {
      const links = container.querySelectorAll<HTMLElement>('[data-type="noteLink"]');
      expect(links.length).toBe(2);
      return links[1]!;
    });
    fireEvent.click(secondLink);

    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('全新灵感主题');
      expect(screen.getByText('已创建并打开《全新灵感主题》')).toBeTruthy();
    });
    const createdInFolder = Array.from(api.notes.values()).find((n) => n.title === '全新灵感主题');
    expect(createdInFolder?.folder_id).toBe(engFolder.id);
    expect(createdInFolder?.database_id).toBeNull();

    // 3) Open database note and click unresolved `根级概念笔记` -> auto-creates at root (folder_id: null)
    fireEvent.click(screen.getByTestId('nav-database-root'));
    fireEvent.click(await screen.findByText('数据表任务'));
    const dbLink = await waitFor(() => {
      const el = container.querySelector<HTMLElement>('[data-type="noteLink"]');
      expect(el).not.toBeNull();
      return el!;
    });
    fireEvent.click(dbLink);

    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('根级概念笔记');
      expect(screen.getByText('已创建并打开《根级概念笔记》')).toBeTruthy();
    });
    const createdAtRoot = Array.from(api.notes.values()).find((n) => n.title === '根级概念笔记');
    expect(createdAtRoot?.folder_id).toBeNull();
    expect(createdAtRoot?.database_id).toBeNull();
    expect(dbNote.id).toBeTruthy();
  });

  it('creates and links a new note inline in current folder via NoteLinkMenu onCreateAndLinkNote', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '灵感库' });
    const hostNote = await api.createNote({
      title: '写作草稿',
      folder_id: folder.id,
      content: '',
    });

    const { container } = render(<App api={api} />);

    fireEvent.click(await screen.findByTestId(`folder-toggle-${folder.id}`));
    fireEvent.click(await screen.findByTestId(`sidebar-note-${hostNote.id}`));

    await waitFor(() => {
      expect(container.querySelector('.mote-prosemirror[contenteditable="true"]')).not.toBeNull();
    });

    // Trigger `[[` wikilink menu via pasted text
    act(() => {
      pasteTextIntoEditor(container, '参考 [[新架构草案');
    });

    const createOption = await screen.findByRole('option', {
      name: /\+ 创建并链接 "新架构草案"/,
    });
    fireEvent.click(createOption);

    await waitFor(() => {
      const created = Array.from(api.notes.values()).find((n) => n.title === '新架构草案');
      expect(created).toBeTruthy();
      expect(created?.folder_id).toBe(folder.id);

      const inserted = container.querySelector<HTMLElement>('[data-type="noteLink"]');
      expect(inserted).not.toBeNull();
      expect(inserted?.getAttribute('data-target-id')).toBe(created?.id);
      expect(inserted?.getAttribute('data-link-state')).toBe('resolved');
      expect(inserted?.textContent).toContain('新架构草案');
    });
  });

  it('live-refreshes BacklinksSection on SSE updates from another note without interrupting editor focus', async () => {
    const api = new MockMoteApi();
    const targetNote = await api.createNote({
      title: '知识中枢',
      content: '正在持续写作的内容',
    });
    const sourceNote = await api.createNote({
      title: '外部引用文档',
      content: '初始无链接',
    });

    const { container } = render(<App api={api} />);

    fireEvent.click(await screen.findByTestId(`note-paper-card-${targetNote.id}`));
    await screen.findByTestId('canvas-title-input');

    const pm = await waitFor(() => {
      const el = container.querySelector<HTMLElement>('.mote-prosemirror[contenteditable="true"]');
      expect(el).not.toBeNull();
      return el!;
    });
    act(() => {
      pm.focus();
    });
    expect(document.activeElement).toBe(pm);
    expect(screen.queryByTestId('backlinks-section')).toBeNull();

    // External writer adds a link to targetNote and broadcasts SSE
    await api.patchNote(sourceNote.id, {
      content_json: {
        type: 'doc',
        content: [
          {
            type: 'paragraph',
            content: [
              { type: 'text', text: '外部 CLI 新增引用 ' },
              {
                type: 'noteLink',
                attrs: {
                  targetId: targetNote.id,
                  label: '知识中枢',
                  heading: '',
                  trigger: 'wikilink',
                },
              },
            ],
          },
        ],
      },
    });
    act(() => {
      api.emitEvent({ entity: 'note', id: sourceNote.id, action: 'upsert' });
    });

    const item = await screen.findByTestId(`backlink-item-${sourceNote.id}`);
    expect(item.textContent).toContain('外部引用文档');
    expect(screen.getByTestId('note-backlinks-pill').textContent).toContain('1 篇反链');
    // Editor focus remains completely undisturbed!
    expect(document.activeElement).toBe(pm);
  });

  it('supports navigation history stack (‹ ›, Cmd+[/], Alt+Arrows, mouse side buttons) and skips deleted notes', async () => {
    const api = new MockMoteApi();
    const n1 = await api.createNote({ title: '笔记一', content: '内容一' });
    const n2 = await api.createNote({ title: '笔记二', content: '内容二' });
    const n3 = await api.createNote({ title: '笔记三', content: '内容三' });

    render(<App api={api} />);
    await screen.findByTestId('documents-home-view');

    // Initially no back or forward history
    expect((screen.getByTestId('nav-history-back') as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByTestId('nav-history-forward') as HTMLButtonElement).disabled).toBe(true);

    // Visit Home -> n1 -> n2 -> n3
    fireEvent.click(await screen.findByTestId(`note-paper-card-${n1.id}`));
    expect((await screen.findByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记一');

    fireEvent.click(screen.getByTestId(`sidebar-note-${n2.id}`));
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记二');
    });

    fireEvent.click(screen.getByTestId(`sidebar-note-${n3.id}`));
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记三');
    });

    // Cmd+[ navigates back to n2
    fireEvent.keyDown(window, { key: '[', metaKey: true });
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记二');
    });

    // Mouse side button 4 navigates forward to n3
    fireEvent.mouseUp(window, { button: 4 });
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记三');
    });

    // Delete n2 externally and refresh workspace via SSE
    await api.deleteNote(n2.id);
    act(() => {
      api.emitEvent({ entity: 'note', id: n2.id, action: 'delete' });
    });
    await waitFor(() => {
      expect(screen.queryByTestId(`sidebar-note-${n2.id}`)).toBeNull();
    });

    // Going back via Alt+ArrowLeft skips deleted n2 and lands directly on n1!
    fireEvent.keyDown(window, { key: 'ArrowLeft', altKey: true });
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记一');
    });

    // Clicking topbar › button skips deleted n2 and returns to n3
    fireEvent.click(screen.getByTestId('nav-history-forward'));
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记三');
    });

    // Mouse side button 3 goes back to n1, then topbar ‹ goes back to Home
    fireEvent.mouseUp(window, { button: 3 });
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('笔记一');
    });
    fireEvent.click(screen.getByTestId('nav-history-back'));
    await screen.findByTestId('documents-home-view');
  });

  it('opens RevisionHistoryModal, shows line diff & full snapshot preview, and restores revision into live editor', async () => {
    const api = new MockMoteApi();
    const note = await api.createNote({
      title: '设计文档（新版）',
      content: '第一段保留\n第二段新版内容\n第三段新增',
    });
    api.seedRevision(note.id, {
      id: 'rev-old',
      note_id: note.id,
      title: '设计文档（初稿）',
      excerpt: '第一段保留 第二段初稿',
      plain_text: '第一段保留\n第二段初稿',
      content_json: {
        type: 'doc',
        content: [
          { type: 'paragraph', content: [{ type: 'text', text: '第一段保留' }] },
          { type: 'paragraph', content: [{ type: 'text', text: '第二段初稿' }] },
        ],
      },
      reason: 'auto',
      created_at: Date.now() - 600_000,
    });

    const { container } = render(<App api={api} />);
    fireEvent.click(await screen.findByTestId(`note-paper-card-${note.id}`));
    await screen.findByTestId('note-canvas');

    // Open … menu -> 版本历史
    fireEvent.click(screen.getByTestId('canvas-more-btn'));
    fireEvent.click(await screen.findByTestId('canvas-revision-history-btn'));

    const modal = await screen.findByTestId('revision-history-modal');
    expect(within(modal).getByTestId('revision-item-rev-old').textContent).toContain('自动快照');

    // Diff view displays removed and added lines
    const diffView = await within(modal).findByTestId('revision-diff-view');
    expect(diffView.textContent).toContain('第二段初稿');
    expect(diffView.textContent).toContain('第二段新版内容');
    expect(diffView.querySelector('[data-diff-kind="removed"]')).not.toBeNull();
    expect(diffView.querySelector('[data-diff-kind="added"]')).not.toBeNull();

    // Switch to full snapshot preview
    fireEvent.click(within(modal).getByTestId('revision-mode-preview'));
    const preview = await within(modal).findByTestId('revision-preview-view');
    expect(preview.textContent).toContain('设计文档（初稿）');
    expect(preview.textContent).toContain('第二段初稿');

    // Restore revision -> updates title, live editor content, and shows toast
    fireEvent.click(within(modal).getByTestId('revision-restore-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('revision-history-modal')).toBeNull();
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe(
        '设计文档（初稿）',
      );
      expect(container.querySelector('.mote-prosemirror')?.textContent).toContain('第二段初稿');
    });
    expect(screen.getByText('已恢复历史版本')).toBeTruthy();
  });

  it('upgrades SettingsModal with Markdown/Zip import and Desktop settings with SSE sync', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '导入收件箱' });

    render(<App api={api} />);
    await screen.findByTestId('documents-home-view');

    // Open Settings -> Desktop & Paste section on default tab
    fireEvent.click(screen.getByTestId('nav-settings'));
    const modal = await screen.findByTestId('settings-modal');
    const desktopSection = within(modal).getByTestId('settings-desktop-section');

    // Toggle auto_localize_images & hide_on_close
    fireEvent.click(within(desktopSection).getByTestId('toggle-auto-localize-images'));
    await waitFor(() => {
      expect(api.desktopSettings.auto_localize_images).toBe(false);
    });
    fireEvent.click(within(desktopSection).getByTestId('toggle-hide-on-close'));
    await waitFor(() => {
      expect(api.desktopSettings.hide_on_close).toBe(false);
    });

    // Click hotkey preset & custom input
    fireEvent.click(within(desktopSection).getByTestId('hotkey-preset-Cmd+Shift+N'));
    await waitFor(() => {
      expect(api.desktopSettings.quicknote_hotkey).toBe('Cmd+Shift+N');
    });

    // Simulate external SSE desktop_settings update
    api.desktopSettings.quicknote_hotkey = 'Ctrl+Shift+M';
    act(() => {
      api.emitEvent({ entity: 'desktop_settings', id: 'default', action: 'upsert' });
    });
    await waitFor(() => {
      expect(
        (within(desktopSection).getByTestId('quicknote-hotkey-input') as HTMLInputElement).value,
      ).toBe('Ctrl+Shift+M');
    });

    // Switch to 本地数据与导出 tab -> test Markdown & Zip import
    fireEvent.click(within(modal).getByText('本地数据与导出'));
    const importSection = await within(modal).findByTestId('settings-import-section');

    // Select target folder
    fireEvent.change(within(importSection).getByTestId('import-target-folder-select'), {
      target: { value: folder.id },
    });

    // Multi-file Markdown import
    const mdFile1 = new File(['# 笔记A\n[[笔记B]]'], 'notes/a.md', { type: 'text/markdown' });
    const mdFile2 = new File(['# 笔记B'], 'notes/b.md', { type: 'text/markdown' });
    fireEvent.change(within(importSection).getByTestId('import-md-input'), {
      target: { files: [mdFile1, mdFile2] },
    });

    const summary = await within(importSection).findByTestId('import-result-summary');
    expect(api.importMarkdownCalls).toHaveLength(1);
    expect(api.importMarkdownCalls[0]?.folder_id).toBe(folder.id);
    expect(api.importMarkdownCalls[0]?.files).toHaveLength(2);
    expect(summary.textContent).toContain('2');

    // Zip archive import
    const zipFile = new File([new Uint8Array([80, 75, 5, 6])], 'obsidian.zip', {
      type: 'application/zip',
    });
    fireEvent.change(within(importSection).getByTestId('import-zip-input'), {
      target: { files: [zipFile] },
    });
    await waitFor(() => {
      expect(api.importZipCalls).toHaveLength(1);
      expect(api.importZipCalls[0]).toEqual({ filename: 'obsidian.zip', folderId: folder.id });
    });
    expect(within(importSection).getByTestId('import-result-summary').textContent).toContain('4');
  });

  it('persists recently opened notes in localStorage and prioritizes 最近打开 in empty-state Cmd+K', async () => {
    const api = new MockMoteApi();
    const n1 = await api.createNote({ title: '清晨计划', content: 'A' });
    const n2 = await api.createNote({ title: '晚间复盘', content: 'B' });
    const deleted = await api.createNote({ title: '待删笔记', content: 'C' });

    render(<App api={api} />);
    await screen.findByTestId('documents-home-view');

    // Open n1 -> deleted -> n2
    fireEvent.click(await screen.findByTestId(`note-paper-card-${n1.id}`));
    await screen.findByTestId('note-canvas');
    fireEvent.click(screen.getByTestId(`sidebar-note-${deleted.id}`));
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('待删笔记');
    });
    fireEvent.click(screen.getByTestId(`sidebar-note-${n2.id}`));
    await waitFor(() => {
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('晚间复盘');
    });

    // Verify localStorage recorded mote.recentNoteIds
    const stored = JSON.parse(window.localStorage.getItem(RECENT_NOTE_IDS_STORAGE_KEY) || '[]');
    expect(stored.slice(0, 3)).toEqual([n2.id, deleted.id, n1.id]);

    // Soft-delete `deleted` note
    await api.deleteNote(deleted.id);
    act(() => {
      api.emitEvent({ entity: 'note', id: deleted.id, action: 'delete' });
    });
    await waitFor(() => {
      expect(screen.queryByTestId(`sidebar-note-${deleted.id}`)).toBeNull();
    });

    // Open Cmd+K with empty query -> shows 最近打开 without deleted note, ↓ + Enter switches to n1 in 0.2s!
    fireEvent.keyDown(window, { key: 'k', metaKey: true });
    const searchModal = await screen.findByTestId('command-search-modal');
    const recentGroup = within(searchModal).getByTestId('search-recent-opened-group');
    expect(recentGroup.textContent).toContain('最近打开');
    expect(within(recentGroup).queryByTestId(`search-recent-opened-${deleted.id}`)).toBeNull();
    expect(within(recentGroup).getByTestId(`search-recent-opened-${n2.id}`)).toBeTruthy();
    expect(within(recentGroup).getByTestId(`search-recent-opened-${n1.id}`)).toBeTruthy();

    const searchInput = within(searchModal).getByTestId('search-modal-input');
    fireEvent.keyDown(searchInput, { key: 'ArrowDown' });
    fireEvent.keyDown(searchInput, { key: 'Enter' });

    await waitFor(() => {
      expect(screen.queryByTestId('command-search-modal')).toBeNull();
      expect((screen.getByTestId('canvas-title-input') as HTMLInputElement).value).toBe('清晨计划');
    });
  });

  it('toggles ShortcutsModal via Cmd+/ (and Ctrl+/) and Esc', async () => {
    const api = new MockMoteApi();
    render(<App api={api} />);
    await screen.findByTestId('documents-home-view');

    fireEvent.keyDown(window, { key: '/', metaKey: true });
    const modal = await screen.findByTestId('shortcuts-modal');
    expect(modal.textContent).toContain('快捷键速查');
    expect(modal.textContent).toContain('双链与跳转');
    expect(modal.textContent).toContain('页内查找与替换');
    expect(modal.textContent).toContain('多栏排版与大纲');

    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('shortcuts-modal')).toBeNull();
    });

    // Also opens via Ctrl+/
    fireEvent.keyDown(window, { key: '/', ctrlKey: true });
    await screen.findByTestId('shortcuts-modal');
    fireEvent.keyDown(window, { key: '/', ctrlKey: true });
    await waitFor(() => {
      expect(screen.queryByTestId('shortcuts-modal')).toBeNull();
    });
  });

  it('supports Sidebar folder right-click context menu and F2 inline rename (Enter commits, Esc cancels)', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '研发笔记' });

    render(<App api={api} />);
    await screen.findByTestId('documents-home-view');

    const folderBtn = await screen.findByTestId(`sidebar-folder-${folder.id}`);

    // Right-click opens context menu with all 4 required actions
    fireEvent.contextMenu(folderBtn, { clientX: 120, clientY: 160 });
    const ctxMenu = await screen.findByTestId('sidebar-folder-context-menu');
    expect(within(ctxMenu).getByTestId('folder-ctx-new-note').textContent).toContain(
      '在此目录新建笔记',
    );
    expect(within(ctxMenu).getByTestId('folder-ctx-new-subfolder').textContent).toContain(
      '新建子目录',
    );
    expect(within(ctxMenu).getByTestId('folder-ctx-rename').textContent).toContain('重命名');
    expect(within(ctxMenu).getByTestId('folder-ctx-delete').textContent).toContain('删除目录');

    // Escape closes context menu
    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('sidebar-folder-context-menu')).toBeNull();
    });

    // Focus folder and press F2 -> inline rename; Esc cancels cleanly
    folderBtn.focus();
    fireEvent.keyDown(folderBtn, { key: 'F2' });
    const renameInput = (await screen.findByTestId(
      'sidebar-folder-rename-input',
    )) as HTMLInputElement;
    expect(renameInput.value).toBe('研发笔记');
    fireEvent.change(renameInput, { target: { value: '临时改动' } });
    fireEvent.keyDown(renameInput, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('sidebar-folder-rename-input')).toBeNull();
    });
    expect(api.folders[0]?.name).toBe('研发笔记');

    // Select folder, press global F2 -> Enter commits new name
    fireEvent.click(await screen.findByTestId(`sidebar-folder-${folder.id}`));
    fireEvent.keyDown(window, { key: 'F2' });
    const renameInput2 = (await screen.findByTestId(
      'sidebar-folder-rename-input',
    )) as HTMLInputElement;
    fireEvent.change(renameInput2, { target: { value: '系统架构' } });
    fireEvent.keyDown(renameInput2, { key: 'Enter' });

    await waitFor(() => {
      expect(api.folders[0]?.name).toBe('系统架构');
    });
  });

  it('wires showToc=false in QuickNote mode and showToc=true in full NoteCanvas', async () => {
    const api = new MockMoteApi();
    const note = await api.createNote({
      title: '长文档大纲测试',
      content_json: {
        type: 'doc',
        content: [
          { type: 'heading', attrs: { level: 1 }, content: [{ type: 'text', text: '第一章' }] },
          { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: '第二节' }] },
        ],
      },
    });

    // Full canvas renders FloatingToc when headings exist
    const { unmount } = render(<App api={api} />);
    fireEvent.click(await screen.findByTestId(`note-paper-card-${note.id}`));
    await screen.findByTestId('note-canvas');
    await waitFor(() => {
      expect(document.querySelector('.mote-floating-toc')).not.toBeNull();
    });
    unmount();

    // QuickNote mode disables FloatingToc (showToc=false)
    render(<App api={api} initialSearch="?quicknote=1" />);
    await screen.findByTestId('quicknote-window');
    await screen.findByTestId('note-canvas');
    expect(document.querySelector('.mote-floating-toc')).toBeNull();
  });

  it('supports standalone Whiteboards gallery, folder tree access, NoteCard jump + ⌘[ back navigation, ⌘K search, ⌘/ shortcuts, and Trash restore', async () => {
    const api = new MockMoteApi();
    const folder = await api.createFolder({ name: '研发架构' });
    const targetNote = await api.createNote({
      title: '本地存储设计',
      content: 'SQLite WAL 与 CAS 媒体仓库',
      folder_id: folder.id,
    });
    const wb = await api.createWhiteboard({
      title: '系统拓扑白板',
      folder_id: folder.id,
      scene_json: {
        version: 1,
        viewport: { x: 0, y: 0, zoom: 1 },
        elements: [
          {
            id: 'nc-1',
            type: 'noteCard',
            x: 120,
            y: 120,
            width: 260,
            height: 144,
            strokeColor: 'ink',
            fillColor: 'paper',
            strokeWidth: 1,
            strokeStyle: 'solid',
            opacity: 1,
            noteId: targetNote.id,
            title: targetNote.title,
            folderPath: '研发架构',
            excerpt: targetNote.excerpt,
          },
        ],
      },
      thumbnail_svg: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 80"><rect width="100" height="60"/></svg>',
    });

    render(<App api={api} />);

    // 1) Sidebar displays top-level "白板" entry with count 1 and folder-owned whiteboard in tree
    const navWhiteboards = await screen.findByTestId('nav-whiteboards');
    expect(navWhiteboards.textContent).toContain('白板');
    expect(navWhiteboards.textContent).toContain('1');

    fireEvent.click(await screen.findByTestId(`folder-toggle-${folder.id}`));
    expect(await screen.findByTestId(`sidebar-whiteboard-${wb.id}`)).toBeTruthy();

    // 2) Open Whiteboards Gallery and open the whiteboard workspace
    fireEvent.click(navWhiteboards);
    await screen.findByTestId('whiteboards-view');
    const wbCard = await screen.findByTestId(`whiteboard-card-${wb.id}`);
    expect(wbCard.textContent).toContain('系统拓扑白板');
    expect(wbCard.textContent).toContain('1 个元素');

    fireEvent.click(within(wbCard).getByLabelText('打开白板 系统拓扑白板'));
    await screen.findByTestId('whiteboard-workspace-view');
    expect((await screen.findByTestId('whiteboard-title-input') as HTMLInputElement).value).toBe(
      '系统拓扑白板',
    );

    // 3) Click ↗ on Mote NoteCard inside whiteboard -> opens note -> press ⌘[ returns to whiteboard!
    fireEvent.click(await screen.findByTestId(`wb-notecard-jump-${targetNote.id}`));
    await screen.findByTestId('note-canvas');
    expect((await screen.findByTestId('canvas-title-input') as HTMLInputElement).value).toBe(
      '本地存储设计',
    );

    fireEvent.keyDown(window, { key: '[', metaKey: true });
    await screen.findByTestId('whiteboard-workspace-view');

    // 4) Soft-delete whiteboard -> appears in TrashView -> restore back to gallery
    fireEvent.click(screen.getByTestId('wb-delete-btn'));
    await screen.findByTestId('whiteboards-view');

    fireEvent.click(screen.getByTestId('nav-trash'));
    await screen.findByTestId('trash-view');
    expect(await screen.findByTestId(`trash-whiteboard-${wb.id}`)).toBeTruthy();

    fireEvent.click(screen.getByTestId(`trash-wb-restore-${wb.id}`));
    await waitFor(() => {
      expect(screen.queryByTestId(`trash-whiteboard-${wb.id}`)).toBeNull();
    });

    // 5) ⌘K CommandSearch finds the restored whiteboard and opens it directly
    fireEvent.keyDown(window, { key: 'k', metaKey: true });
    const searchInput = await screen.findByTestId('search-modal-input');
    fireEvent.change(searchInput, { target: { value: '拓扑' } });
    fireEvent.click(await screen.findByTestId(`search-wb-hit-${wb.id}`));
    await screen.findByTestId('whiteboard-workspace-view');

    // 6) ⌘/ ShortcutsModal includes the whiteboard shortcut group
    fireEvent.keyDown(window, { key: '/', metaKey: true });
    const shortcutsModal = await screen.findByTestId('shortcuts-modal');
    expect(shortcutsModal.textContent).toContain('无限白板');
  });

  it('exits standalone whiteboard when creating a blank note (+ / ⌘N) or instantiating a template, and applies Dark-mode thumbnail contrast classes', async () => {
    const api = new MockMoteApi();
    const tpl = await api.createTemplate({
      name: '周报模板',
      scope: 'note',
      title_pattern: '周报 {{date}}',
      content_json: {
        type: 'doc',
        content: [{ type: 'paragraph', content: [{ type: 'text', text: '本周进展' }] }],
      },
    });
    const wb = await api.createWhiteboard({
      title: '路线图白板',
      thumbnail_svg:
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 60"><rect width="80" height="40" stroke="#1f2329" fill="#ffffff"/></svg>',
    });

    render(<App api={api} />);

    // Open whiteboards gallery and verify Dark-mode adaptive filter classes exist on thumbnail img
    fireEvent.click(await screen.findByTestId('nav-whiteboards'));
    const card = await screen.findByTestId(`whiteboard-card-${wb.id}`);
    const thumbImg = card.querySelector('img') as HTMLImageElement;
    expect(thumbImg).toBeTruthy();
    expect(thumbImg.className).toContain('dark:invert-[0.88]');
    expect(thumbImg.className).toContain('dark:hue-rotate-180');

    // Open standalone whiteboard
    fireEvent.click(within(card).getByLabelText('打开白板 路线图白板'));
    await screen.findByTestId('whiteboard-workspace-view');

    // 1) Click sidebar "+" new blank note -> exits whiteboard and opens the new note
    fireEvent.click(screen.getByTestId('sidebar-new-note-btn'));
    await screen.findByTestId('note-canvas');
    expect(screen.queryByTestId('whiteboard-workspace-view')).toBeNull();

    // ⌘[ returns back to the whiteboard!
    fireEvent.keyDown(window, { key: '[', metaKey: true });
    await screen.findByTestId('whiteboard-workspace-view');

    // 2) Press ⌘N while on whiteboard -> exits whiteboard and opens a blank note
    fireEvent.keyDown(window, { key: 'n', metaKey: true });
    await screen.findByTestId('note-canvas');
    expect(screen.queryByTestId('whiteboard-workspace-view')).toBeNull();

    // ⌘[ returns back to whiteboard again
    fireEvent.keyDown(window, { key: '[', metaKey: true });
    await screen.findByTestId('whiteboard-workspace-view');

    // 3) ⌘K -> instantiate template while on whiteboard -> exits whiteboard and opens instantiated note
    fireEvent.keyDown(window, { key: 'k', metaKey: true });
    const searchInput = await screen.findByTestId('search-modal-input');
    fireEvent.change(searchInput, { target: { value: '周报' } });
    fireEvent.click(await screen.findByTestId(`search-template-note-${tpl.id}`));
    await screen.findByTestId('note-canvas');
    expect(screen.queryByTestId('whiteboard-workspace-view')).toBeNull();
  });

  it('shows referencing standalone whiteboards in Note BacklinksSection, jumps to whiteboard with ⌘[ return, and attaches notes from WhiteboardWorkspaceView topbar', async () => {
    const api = new MockMoteApi();
    const attachedNote = await api.createNote({
      title: '知识图谱节点',
      content: '被白板引用的核心笔记',
    });
    const unattachedNote = await api.createNote({
      title: '孤立笔记',
      content: '没有反链也没有白板引用',
    });
    const standaloneWb = await api.createWhiteboard({
      title: '战略全景图',
      is_embedded: false,
      scene_json: {
        version: 1,
        viewport: { x: 0, y: 0, zoom: 1 },
        elements: [
          {
            id: 'nc-ref-1',
            type: 'noteCard',
            x: 80,
            y: 80,
            width: 280,
            height: 160,
            strokeColor: 'ink',
            fillColor: 'paper',
            strokeWidth: 1,
            strokeStyle: 'solid',
            opacity: 1,
            noteId: attachedNote.id,
            title: attachedNote.title,
            folderPath: '',
            excerpt: attachedNote.excerpt,
            displayMode: 'compact',
          },
        ],
      },
    });
    // Embedded whiteboard referencing the same note MUST NOT appear in "所在白板"
    const embeddedWb = await api.createWhiteboard({
      title: '隐藏内嵌图',
      is_embedded: true,
      scene_json: {
        version: 1,
        viewport: { x: 0, y: 0, zoom: 1 },
        elements: [
          {
            id: 'nc-emb-1',
            type: 'noteCard',
            x: 80,
            y: 80,
            width: 280,
            height: 160,
            strokeColor: 'ink',
            fillColor: 'paper',
            strokeWidth: 1,
            strokeStyle: 'solid',
            opacity: 1,
            noteId: attachedNote.id,
            title: attachedNote.title,
          },
        ],
      },
    });

    render(<App api={api} />);

    // 1) Unattached note with 0 backlinks and 0 whiteboards -> BacklinksSection has 0 DOM nodes!
    fireEvent.click(await screen.findByTestId(`note-paper-card-${unattachedNote.id}`));
    await screen.findByTestId('canvas-title-input');
    expect(screen.queryByTestId('backlinks-section')).toBeNull();
    expect(screen.queryByTestId('note-whiteboards-pill')).toBeNull();

    // 2) Open attachedNote -> displays "所在白板 · 1" with standaloneWb (excluding embeddedWb)
    fireEvent.click(screen.getByTestId(`sidebar-note-${attachedNote.id}`));
    const wbSection = await screen.findByTestId('backlinks-whiteboards-section');
    expect(wbSection.textContent).toContain('所在白板 · 1');
    expect(wbSection.textContent).toContain('战略全景图');
    expect(screen.queryByTestId(`backlink-whiteboard-${embeddedWb.id}`)).toBeNull();
    expect(screen.getByTestId('note-whiteboards-pill').textContent).toContain('1 块白板');

    // 3) Click whiteboard card -> navigates into WhiteboardWorkspaceView -> ⌘[ returns to note!
    fireEvent.click(screen.getByTestId(`backlink-whiteboard-${standaloneWb.id}`));
    await screen.findByTestId('whiteboard-workspace-view');
    expect((await screen.findByTestId('whiteboard-title-input') as HTMLInputElement).value).toBe(
      '战略全景图',
    );

    // 4) Topbar "附加笔记" button opens picker -> create new note & attach directly
    fireEvent.click(screen.getByTestId('wb-attach-note-btn'));
    const searchInput = await screen.findByTestId('whiteboard-notecard-search-input');
    fireEvent.change(searchInput, { target: { value: '白板新想法' } });
    fireEvent.click(screen.getByTestId('whiteboard-notecard-create-attach'));

    await waitFor(() => {
      expect(screen.queryByTestId('whiteboard-notecard-picker')).toBeNull();
      expect(screen.getByTestId('whiteboard-workspace-view').textContent).toContain('白板新想法');
    });

    // 5) ⌘[ navigates back to the original note seamlessly
    fireEvent.keyDown(window, { key: '[', metaKey: true });
    await waitFor(() => {
      const titleInput = screen.getByTestId('canvas-title-input') as HTMLInputElement;
      expect(titleInput.value).toBe('知识图谱节点');
    });
  });
});

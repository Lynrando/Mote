import Dexie, { type EntityTable, type Table } from 'dexie';
import type {
  BlobRecord,
  DatabaseRecord,
  FolderRecord,
  NotePropertyValueRecord,
  NoteRecord,
  NoteYjsStateRecord,
  PropertyDefinitionRecord,
  SyncMetaRecord,
  SyncOutboxRecord,
  ViewRecord,
} from './types';

export class MoteDB extends Dexie {
  folders!: EntityTable<FolderRecord, 'id'>;
  notes!: EntityTable<NoteRecord, 'id'>;
  note_yjs_states!: EntityTable<NoteYjsStateRecord, 'note_id'>;
  databases!: EntityTable<DatabaseRecord, 'id'>;
  property_definitions!: EntityTable<PropertyDefinitionRecord, 'id'>;
  note_property_values!: Table<NotePropertyValueRecord, [string, string]>;
  views!: EntityTable<ViewRecord, 'id'>;
  blobs!: EntityTable<BlobRecord, 'sha256'>;
  sync_outbox!: EntityTable<SyncOutboxRecord, 'local_seq'>;
  sync_meta!: EntityTable<SyncMetaRecord, 'key'>;

  constructor(name: string = 'mote_db') {
    super(name);
    this.version(1).stores({
      folders: '&id, parent_id, sort_order, deleted_at',
      notes:
        '&id, folder_id, database_id, updated_hlc, deleted_at, pinned, [folder_id+deleted_at], [database_id+deleted_at]',
      note_yjs_states: '&note_id, local_dirty',
      databases: '&id, sort_order, deleted_at',
      property_definitions: '&id, database_id, [database_id+sort_order], deleted_at',
      note_property_values: '&[note_id+property_id], note_id, property_id, updated_hlc',
      views: '&id, database_id, [database_id+sort_order], deleted_at',
      blobs: '&sha256, sync_status',
      sync_outbox: '++local_seq, &op_id, kind, entity_id, created_at',
      sync_meta: '&key',
    });
  }
}

export function createMoteDB(name: string = 'mote_db'): MoteDB {
  return new MoteDB(name);
}

export const defaultDb: MoteDB = createMoteDB('mote_db');

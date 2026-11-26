import { createContext, useContext } from 'react';
import { defaultDb, MoteRepository, type MoteDB } from '../db';
import { TwoTierSearchEngine } from '../search';
import {
  BlobStore,
  SyncApiClient,
  SyncEngine,
  YjsManager,
  type InstanceConflictInfo,
  type PushWarning,
  type SyncStatusSnapshot,
} from '../sync';

export interface ToastItem {
  id: string;
  tone: 'info' | 'warning' | 'success' | 'error';
  title: string;
  description?: string;
  actionLabel?: string;
  onAction?: () => void;
}

export interface MoteServices {
  db: MoteDB;
  repo: MoteRepository;
  yjsManager: YjsManager;
  blobStore: BlobStore;
  apiClient: SyncApiClient;
  syncEngine: SyncEngine;
  searchEngine: TwoTierSearchEngine;
  destroy: () => void;
}

export function createMoteServices(opts?: {
  db?: MoteDB;
  onInstanceConflict?: (info: InstanceConflictInfo) => void;
  onWarnings?: (warnings: PushWarning[]) => void;
  onNoteRevived?: (noteId: string) => void;
  onAuthRequired?: () => void;
}): MoteServices {
  const db = opts?.db ?? defaultDb;
  const repo = new MoteRepository(db);
  const blobStore = new BlobStore(db);
  const yjsManager = new YjsManager(repo);
  const apiClient = new SyncApiClient({
    baseUrl: '',
    getDeviceId: () => repo.getDeviceId(),
    getAuthToken: () => repo.getSyncMeta('auth_token'),
  });
  const syncEngine = new SyncEngine({
    repo,
    yjsManager,
    blobStore,
    apiClient,
    onInstanceConflict: opts?.onInstanceConflict,
    onWarnings: opts?.onWarnings,
    onNoteRevived: opts?.onNoteRevived,
    onAuthRequired: opts?.onAuthRequired,
  });
  const searchEngine = new TwoTierSearchEngine();

  return {
    db,
    repo,
    yjsManager,
    blobStore,
    apiClient,
    syncEngine,
    searchEngine,
    destroy: () => {
      syncEngine.stop();
      blobStore.revokeAllUrls();
    },
  };
}

export interface MoteContextValue {
  services: MoteServices;
  syncStatus: SyncStatusSnapshot;
  serverUrl: string;
  isConnected: boolean;
  deviceId: string;
  connectServer: (url: string, authToken?: string) => Promise<void>;
  disconnectServer: () => Promise<void>;
  triggerSync: () => Promise<void>;
  pushToast: (toast: Omit<ToastItem, 'id'>) => void;
  dismissToast: (id: string) => void;
}

export const MoteContext = createContext<MoteContextValue | null>(null);

export function useMote(): MoteContextValue {
  const ctx = useContext(MoteContext);
  if (!ctx) {
    throw new Error('useMote must be used inside MoteContext.Provider');
  }
  return ctx;
}

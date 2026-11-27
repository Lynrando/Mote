import { createContext, useContext } from 'react';
import type { MoteApi } from '../api/client';
import type {
  DesktopSettings,
  DesktopSettingsPatch,
  ServerChangeEvent,
  ServerMeta,
} from '../core/types';

export interface ToastItem {
  id: string;
  tone: 'info' | 'warning' | 'success' | 'error';
  title: string;
  description?: string;
  actionLabel?: string;
  onAction?: () => void;
}

export interface MoteContextValue {
  api: MoteApi;
  meta: ServerMeta | null;
  desktopSettings: DesktopSettings;
  refreshDesktopSettings: () => Promise<DesktopSettings | void>;
  updateDesktopSettings: (patch: DesktopSettingsPatch) => Promise<DesktopSettings>;
  isDesktop: boolean;
  isQuickNote: boolean;
  refreshWorkspace: () => Promise<void>;
  markLocalNoteWrite: (noteId: string) => void;
  isRecentLocalNoteWrite: (noteId: string) => boolean;
  markLocalWhiteboardWrite: (whiteboardId: string) => void;
  isRecentLocalWhiteboardWrite: (whiteboardId: string) => boolean;
  lastEvent: ServerChangeEvent | null;
  eventVersion: number;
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

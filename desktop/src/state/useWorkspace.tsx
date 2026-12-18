import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { MoteApiClient } from '../api/client';
import { SYS_COLLECTION_MEMORY_ID, SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID } from '../types/mote';
import type {
  AppRoute,
  ChangeEvent,
  DesktopSettings,
  NoteDetail,
  PendingRelayPair,
  RelayStatus,
  UIPrefs,
  VaultsInfo,
  WorkspaceSnapshot,
} from '../types/mote';
import type { ToastItem } from '../components/ToastHost';
import {
  clearNotePreviewCache,
  clearWarmCollectionTemplatesCache,
  clearWarmGraphCache,
  clearWarmInboxCache,
  clearWarmNoteRefsCache,
  clearWarmSkillsCache,
  clearWarmWhiteboardCache,
} from './viewWarmCaches';

export function clearAllViewWarmCaches(): void {
  clearWarmInboxCache();
  clearWarmSkillsCache();
  clearWarmCollectionTemplatesCache();
  clearWarmWhiteboardCache();
  clearWarmNoteRefsCache();
  clearWarmGraphCache();
  clearNotePreviewCache(true);
}

function isNonElectronHost(): boolean {
  return typeof window !== 'undefined' && (window.moteDesktop?.isElectron as boolean | undefined) === false;
}

export interface WorkspaceInitialHydration {
  workspace: WorkspaceSnapshot;
  prefs?: Partial<UIPrefs>;
  version?: string;
  apiBaseUrl?: string;
  apiToken?: string;
  revalidate?: Promise<{
    workspace: WorkspaceSnapshot;
    prefs?: Partial<UIPrefs>;
    version?: string;
  } | null>;
}

export interface WorkspaceProviderProps {
  children: React.ReactNode;
  apiBaseUrl?: string;
  apiToken?: string;
  initialRoute?: AppRoute;
  initialHydration?: WorkspaceInitialHydration | null;
  onSnapshotChange?: (snapshot: {
    workspace: WorkspaceSnapshot;
    prefs: UIPrefs;
    version: string;
  }) => void;
}

const DEFAULT_PREFS: UIPrefs = {
  theme_mode: 'system',
  sidebar_width: 220,
  sidebar_collapsed: true,
  recent_note_ids: [],
  language: 'zh-CN',
  startup_open: 'home',
  backspace_to_title: true,
  quick_create_default: 'last',
  last_created_kind: 'note',
  home_view_mode: 'grid',
  home_sort_mode: 'updated',
  manual_order: [],
  onboarding_completed: true,
  opaque_window: false,
  ui_font_scale: 'default',
  page_width: 'standard',
};

const DEFAULT_DESKTOP_SETTINGS: DesktopSettings = {
  quicknote_hotkey: 'Alt+Space',
  hide_on_close: true,
  auto_localize_images: true,
  auto_check_updates: true,
  show_hidden_in_sidebar: false,
  spellcheck: false,
};

interface WorkspaceContextValue {
  api: MoteApiClient;
  ready: boolean;
  dataDir: string;
  version: string;
  workspace: WorkspaceSnapshot | null;
  prefs: UIPrefs;
  desktopSettings: DesktopSettings;
  vaults: VaultsInfo | null;
  relayStatus: RelayStatus | null;
  pendingRelayPair: PendingRelayPair | null;
  isDark: boolean;
  route: AppRoute;
  splitRoute: AppRoute | null;
  canGoBack: boolean;
  canGoForward: boolean;
  commandPaletteOpen: boolean;
  commandPaletteInitial: string;
  shortcutsOpen: boolean;
  lintModalOpen: boolean;
  toasts: ToastItem[];
  sseTick: number;
  lastEvent: ChangeEvent | null;
  navigate: (next: AppRoute, opts?: { split?: boolean }) => void;
  closeSplit: () => void;
  toggleSplit: () => void;
  swapSplitPanes: () => void;
  promoteSplitToPrimary: () => void;
  goBack: () => void;
  goForward: () => void;
  refreshWorkspace: () => Promise<void>;
  refreshRelayStatus: () => Promise<void>;
  clearPendingRelayPair: () => void;
  updatePrefs: (patch: Partial<UIPrefs>) => Promise<void>;
  updateDesktopSettings: (patch: Partial<DesktopSettings>) => Promise<void>;
  switchVault: (dir: string) => Promise<void>;
  openDeepLink: (rawUrl: string) => void;
  setCommandPaletteOpen: (open: boolean, initial?: string) => void;
  setShortcutsOpen: (open: boolean) => void;
  setLintModalOpen: (open: boolean) => void;
  pushToast: (toast: Omit<ToastItem, 'id'>) => void;
  dismissToast: (id: string) => void;
  createAndOpenNote: (opts?: { folderId?: string | null; title?: string; databaseId?: string | null }) => Promise<void>;
  createAndOpenCollection: (opts?: { folderId?: string | null; name?: string }) => Promise<void>;
  createAndOpenWhiteboard: (opts?: { folderId?: string | null; title?: string }) => Promise<void>;
  getNoteCached: (id: string) => NoteDetail | undefined;
  setNoteCached: (detail: NoteDetail) => void;
  prefetchNote: (id: string) => Promise<NoteDetail | null>;
}

const WorkspaceContext = createContext<WorkspaceContextValue | null>(null);

export function parseRelayDeepLink(rawUrl: string): PendingRelayPair | null {
  try {
    const trimmed = rawUrl.trim();
    if (!/^mote:\/\//i.test(trimmed)) return null;
    const u = new URL(trimmed);
    if (u.hostname.toLowerCase() !== 'relay') return null;
    if (u.pathname && u.pathname.replace(/^\/+|\/+$/g, '') !== '') return null;

    const rawEndpoint = (u.searchParams.get('url') || '').trim();
    const code = (u.searchParams.get('code') || '').trim();
    if (!rawEndpoint || !/^[A-Za-z0-9_-]{8,128}$/.test(code)) return null;

    const eu = new URL(rawEndpoint);
    if (eu.username || eu.password || eu.search || eu.hash) return null;
    const scheme = eu.protocol.toLowerCase();
    const host = eu.hostname.toLowerCase();
    if (!host) return null;
    if (scheme === 'http:') {
      if (host !== 'localhost' && host !== '127.0.0.1' && host !== '[::1]' && host !== '::1') {
        return null;
      }
    } else if (scheme !== 'https:') {
      return null;
    }
    const cleanPath = eu.pathname.replace(/\/+$/, '');
    const normalized = `${eu.origin}${cleanPath}`.replace(/\/+$/, '');
    return { endpoint: normalized, code };
  } catch {
    return null;
  }
}

export function parseMoteDeepLink(rawUrl: string): { route: AppRoute; split: boolean } | null {
  try {
    const trimmed = rawUrl.trim();
    if (!/^mote:\/\//i.test(trimmed)) return null;
    const u = new URL(trimmed);
    const host = u.hostname.toLowerCase();
    const seg = decodeURIComponent(u.pathname.replace(/^\/+/, ''));
    const split = u.searchParams.get('split') === '1' || u.searchParams.get('split') === 'true';
    const hashFrag = u.hash ? decodeURIComponent(u.hash.replace(/^#/, '')) : '';
    const heading = u.searchParams.get('heading') || hashFrag || undefined;
    const blockId = u.searchParams.get('block') || undefined;
    if (host === 'note' && seg) return { route: { kind: 'note', noteId: seg, heading, blockId }, split };
    if ((host === 'collection' || host === 'db') && seg) {
      return {
        route: {
          kind: 'collection',
          collectionId: seg,
          viewId: u.searchParams.get('view') || undefined,
          recordId: u.searchParams.get('row') || u.searchParams.get('record') || undefined,
        },
        split,
      };
    }
    if ((host === 'board' || host === 'canvas' || host === 'whiteboard') && seg)
      return { route: { kind: 'whiteboard', whiteboardId: seg }, split };
    if (host === 'inbox') return { route: { kind: 'inbox' }, split: false };
    if (host === 'skills') return { route: { kind: 'skills' }, split: false };
    if (host === 'memory') return { route: { kind: 'collection', collectionId: SYS_COLLECTION_MEMORY_ID }, split };
    if (host === 'graph') return { route: { kind: 'graph', focusId: u.searchParams.get('note') || seg || undefined }, split: false };
    if (host === 'hidden') return { route: { kind: 'hidden' }, split: false };
    if (host === 'settings') return { route: { kind: 'settings' }, split: false };
    if (host === 'home') return { route: { kind: 'home' }, split: false };
    return null;
  } catch {
    return null;
  }
}

export function WorkspaceProvider({
  children,
  apiBaseUrl,
  apiToken,
  initialRoute,
  initialHydration = null,
  onSnapshotChange,
}: WorkspaceProviderProps) {
  const apiRef = useRef<MoteApiClient>(
    new MoteApiClient(
      apiBaseUrl || initialHydration?.apiBaseUrl || undefined,
      apiToken || initialHydration?.apiToken || undefined,
    ),
  );
  const noteCacheRef = useRef<Map<string, NoteDetail>>(new Map());
  const inflightNoteRef = useRef<Map<string, Promise<NoteDetail | null>>>(new Map());
  const initialHydrationRef = useRef(initialHydration);
  const onSnapshotChangeRef = useRef(onSnapshotChange);
  onSnapshotChangeRef.current = onSnapshotChange;

  const [ready, setReady] = useState(() => Boolean(initialHydration));
  const [dataDir, setDataDir] = useState('');
  const [version, setVersion] = useState(() => initialHydration?.version || '0.1.0');
  const [workspace, setWorkspace] = useState<WorkspaceSnapshot | null>(() => initialHydration?.workspace ?? null);
  const workspaceRef = useRef<WorkspaceSnapshot | null>(null);
  workspaceRef.current = workspace;
  const [prefs, setPrefs] = useState<UIPrefs>(() =>
    initialHydration?.prefs ? { ...DEFAULT_PREFS, ...initialHydration.prefs } : DEFAULT_PREFS,
  );
  const [desktopSettings, setDesktopSettings] = useState<DesktopSettings>(DEFAULT_DESKTOP_SETTINGS);
  const [vaults, setVaults] = useState<VaultsInfo | null>(null);
  const [relayStatus, setRelayStatus] = useState<RelayStatus | null>(null);
  const [pendingRelayPair, setPendingRelayPair] = useState<PendingRelayPair | null>(null);
  const [systemDark, setSystemDark] = useState(() =>
    typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches,
  );

  const [nav, setNav] = useState<{ history: AppRoute[]; idx: number }>(() => ({
    history: [initialRoute ?? { kind: 'home' }],
    idx: 0,
  }));
  const recentSyncTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [splitRoute, setSplitRoute] = useState<AppRoute | null>(null);
  const [commandPaletteOpen, setPaletteOpenRaw] = useState(false);
  const [commandPaletteInitial, setCommandPaletteInitial] = useState('');
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [lintModalOpen, setLintModalOpen] = useState(false);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const [sseTick, setSseTick] = useState(0);
  const [lastEvent, setLastEvent] = useState<ChangeEvent | null>(null);

  const route = nav.history[nav.idx] ?? { kind: 'home' };

  const isDark = useMemo(() => {
    if (prefs.theme_mode === 'dark') return true;
    if (prefs.theme_mode === 'light') return false;
    return systemDark;
  }, [prefs.theme_mode, systemDark]);

  // Apply theme and font scale attributes to <html> (single unified Liquid Glass style)
  useEffect(() => {
    const el = document.documentElement;
    el.classList.toggle('dark', isDark);
    delete el.dataset.opaque;
    el.dataset.fontScale = prefs.ui_font_scale || 'default';
  }, [isDark, prefs.ui_font_scale]);

  useEffect(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const listener = (e: MediaQueryListEvent) => setSystemDark(e.matches);
    mq.addEventListener('change', listener);
    return () => mq.removeEventListener('change', listener);
  }, []);

  const setNoteCached = useCallback((detail: NoteDetail) => {
    const cache = noteCacheRef.current;
    cache.delete(detail.id);
    cache.set(detail.id, detail);
    if (cache.size > 32) {
      const oldest = cache.keys().next().value;
      if (oldest) cache.delete(oldest);
    }
  }, []);

  const getNoteCached = useCallback((id: string): NoteDetail | undefined => {
    const cache = noteCacheRef.current;
    const hit = cache.get(id);
    if (hit) {
      cache.delete(id);
      cache.set(id, hit);
    }
    return hit;
  }, []);

  const prefetchNote = useCallback(
    async (id: string): Promise<NoteDetail | null> => {
      if (!id) return null;
      const hit = noteCacheRef.current.get(id);
      if (hit) return hit;
      const pending = inflightNoteRef.current.get(id);
      if (pending) return pending;
      const p = apiRef.current
        .getNote(id)
        .then((detail) => {
          setNoteCached(detail);
          return detail;
        })
        .catch(() => null)
        .finally(() => {
          inflightNoteRef.current.delete(id);
        });
      inflightNoteRef.current.set(id, p);
      return p;
    },
    [setNoteCached],
  );

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  const pushToast = useCallback(
    (toast: Omit<ToastItem, 'id'>) => {
      const id = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
      setToasts((prev) => [...prev.slice(-2), { ...toast, id }]);
      const ttl = toast.kind === 'undo' ? 6000 : toast.kind === 'error' ? 5000 : 2800;
      setTimeout(() => {
        setToasts((prev) => prev.filter((t) => t.id !== id));
      }, ttl);
    },
    [],
  );

  const setCommandPaletteOpen = useCallback((open: boolean, initial = '') => {
    setCommandPaletteInitial(initial);
    setPaletteOpenRaw(open);
  }, []);

  const refreshWorkspace = useCallback(async () => {
    try {
      const ws = await apiRef.current.getWorkspace();
      setWorkspace(ws);
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to sync workspace: ${err instanceof Error ? err.message : String(err)}` });
    }
  }, [pushToast]);

  const refreshRelayStatus = useCallback(async () => {
    try {
      const st = await apiRef.current.getRelayStatus();
      setRelayStatus(st);
    } catch {
      // ignore
    }
  }, []);

  const clearPendingRelayPair = useCallback(() => {
    setPendingRelayPair(null);
  }, []);

  const updatePrefs = useCallback(
    async (patch: Partial<UIPrefs>) => {
      setPrefs((prev) => ({ ...prev, ...patch }));
      if (patch.theme_mode) {
        void window.moteDesktop?.setNativeTheme(patch.theme_mode);
      }
      try {
        const next = await apiRef.current.patchUIPrefs(patch);
        setPrefs((prev) => ({ ...prev, ...next }));
      } catch (err) {
        pushToast({ kind: 'error', message: `Failed to save preference: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [pushToast],
  );

  const updateDesktopSettings = useCallback(
    async (patch: Partial<DesktopSettings>) => {
      try {
        if (typeof patch.quicknote_hotkey === 'string' && window.moteDesktop) {
          const res = await window.moteDesktop.applyQuickNoteHotkey(patch.quicknote_hotkey);
          if (!res.ok) {
            pushToast({ kind: 'error', message: res.error || 'Could not register global shortcut' });
            return;
          }
        }
        if (typeof patch.hide_on_close === 'boolean') {
          void window.moteDesktop?.setHideOnClose(patch.hide_on_close);
        }
        if (typeof patch.spellcheck === 'boolean') {
          void window.moteDesktop?.setSpellcheck(patch.spellcheck);
        }
        const updated = await apiRef.current.patchDesktopSettings(patch);
        setDesktopSettings(updated);
      } catch (err) {
        pushToast({ kind: 'error', message: `Failed to save desktop setting: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [pushToast],
  );

  const navigate = useCallback((rawNext: AppRoute, opts?: { split?: boolean }) => {
    const next: AppRoute =
      rawNext.kind === 'home' && rawNext.folderId === SYS_FOLDER_SKILLS_ID
        ? { kind: 'skills' }
        : rawNext.kind === 'home' && rawNext.folderId === SYS_FOLDER_INBOX_ID
          ? { kind: 'inbox' }
          : rawNext;
    if (opts?.split) {
      setSplitRoute(next);
      return;
    }
    let switchedKind = false;
    setNav((prev) => {
      const cur = prev.history[prev.idx];
      switchedKind = cur?.kind !== next.kind;
      const sliced = prev.history.slice(0, prev.idx + 1);
      const nextHistory = [...sliced.slice(-49), next];
      return { history: nextHistory, idx: nextHistory.length - 1 };
    });

    // Record recent notes/whiteboards (debounced persistence so rapid browsing triggers zero SQLite/SSE churn)
    if (next.kind === 'note' || next.kind === 'whiteboard') {
      const targetId = next.kind === 'note' ? next.noteId : next.whiteboardId;
      let updatedRecent: string[] | null = null;
      setPrefs((cur) => {
        if (cur.recent_note_ids?.[0] === targetId) return cur;
        updatedRecent = [targetId, ...(cur.recent_note_ids || []).filter((id) => id !== targetId)].slice(0, 8);
        return { ...cur, recent_note_ids: updatedRecent };
      });
      if (recentSyncTimerRef.current) clearTimeout(recentSyncTimerRef.current);
      recentSyncTimerRef.current = setTimeout(() => {
        if (updatedRecent) {
          void apiRef.current.patchUIPrefs({ recent_note_ids: updatedRecent }).catch(() => {});
        }
      }, 600);
    }
    // Trim cached decoded bitmaps only when leaving a surface type (keeps note-to-note switching instant)
    if (switchedKind) {
      window.moteDesktop?.clearMemoryCache();
    }
  }, []);

  const goBack = useCallback(() => {
    setNav((prev) => ({ ...prev, idx: Math.max(0, prev.idx - 1) }));
  }, []);

  const goForward = useCallback(() => {
    setNav((prev) => ({ ...prev, idx: Math.min(prev.history.length - 1, prev.idx + 1) }));
  }, []);

  const closeSplit = useCallback(() => setSplitRoute(null), []);
  const toggleSplit = useCallback(() => {
    setSplitRoute((cur) => {
      if (cur) return null;
      // Smart companion pick: open another recent note (different from current) or Home
      const ws = workspaceRef.current;
      if (route.kind === 'note' && ws) {
        const otherId = (prefs.recent_note_ids || []).find(
          (id) => id !== route.noteId && ws.notes.some((n) => !n.deleted_at && !n.effective_hidden && n.id === id),
        );
        if (otherId) return { kind: 'note', noteId: otherId };
        const fallback = ws.notes.find((n) => !n.deleted_at && !n.effective_hidden && !n.database_id && n.id !== route.noteId);
        if (fallback) return { kind: 'note', noteId: fallback.id };
      }
      return route;
    });
  }, [prefs.recent_note_ids, route]);

  const swapSplitPanes = useCallback(() => {
    setSplitRoute((curSplit) => {
      if (!curSplit) return null;
      const prevPrimary = route;
      navigate(curSplit);
      return prevPrimary;
    });
  }, [navigate, route]);

  const promoteSplitToPrimary = useCallback(() => {
    setSplitRoute((curSplit) => {
      if (curSplit) navigate(curSplit);
      return null;
    });
  }, [navigate]);

  const openDeepLink = useCallback(
    (rawUrl: string) => {
      const relayPair = parseRelayDeepLink(rawUrl);
      if (relayPair) {
        setPendingRelayPair(relayPair);
        return;
      }
      const parsed = parseMoteDeepLink(rawUrl);
      if (!parsed) {
        try {
          const u = new URL(rawUrl);
          if (u.hostname.toLowerCase() === 'search') {
            setCommandPaletteOpen(true, u.searchParams.get('q') || '');
            return;
          }
        } catch {
          // ignore
        }
        return;
      }
      // Hidden Space anti-leak guard + smart ID / short-ID / title resolution
      const ws = workspaceRef.current;
      let targetRoute: AppRoute = parsed.route;
      if (targetRoute.kind === 'hidden') return;
      if (ws) {
        if (targetRoute.kind === 'note') {
          const ref = targetRoute.noteId;
          const refLower = ref.toLowerCase();
          const n =
            ws.notes.find((x) => !x.deleted_at && x.id === ref) ??
            ws.notes.find((x) => !x.deleted_at && x.id.startsWith(ref)) ??
            ws.notes.find((x) => !x.deleted_at && (x.title || '').toLowerCase() === refLower);
          if (n?.effective_hidden) {
            pushToast({ kind: 'info', message: 'Item is in Hidden Space' });
            return;
          }
          if (n) targetRoute = { ...targetRoute, noteId: n.id };
        } else if (targetRoute.kind === 'collection') {
          const ref = targetRoute.collectionId;
          const refLower = ref.toLowerCase();
          const c =
            ws.databases.find((x) => !x.deleted_at && x.id === ref) ??
            ws.databases.find((x) => !x.deleted_at && x.id.startsWith(ref)) ??
            ws.databases.find((x) => !x.deleted_at && x.name.toLowerCase() === refLower);
          if (c?.hidden_at) {
            pushToast({ kind: 'info', message: 'Item is in Hidden Space' });
            return;
          }
          if (c) targetRoute = { ...targetRoute, collectionId: c.id };
        } else if (targetRoute.kind === 'whiteboard') {
          const ref = targetRoute.whiteboardId;
          const refLower = ref.toLowerCase();
          const w =
            ws.whiteboards.find((x) => !x.deleted_at && x.id === ref) ??
            ws.whiteboards.find((x) => !x.deleted_at && x.id.startsWith(ref)) ??
            ws.whiteboards.find((x) => !x.deleted_at && x.title.toLowerCase() === refLower);
          if (w?.hidden_at) {
            pushToast({ kind: 'info', message: 'Item is in Hidden Space' });
            return;
          }
          if (w) targetRoute = { ...targetRoute, whiteboardId: w.id };
        } else if (targetRoute.kind === 'graph' && targetRoute.focusId) {
          const ref = targetRoute.focusId;
          const n = ws.notes.find((x) => !x.deleted_at && !x.effective_hidden && (x.id === ref || x.id.startsWith(ref)));
          if (n) targetRoute = { kind: 'graph', focusId: n.id };
        }
      }
      navigate(targetRoute, { split: parsed.split });
    },
    [navigate, pushToast, setCommandPaletteOpen],
  );

  const loadAllFromSidecar = useCallback(async () => {
    const api = apiRef.current;
    const skipDesktopOnly = isNonElectronHost();
    const [ws, loadedPrefs, ds, vaultsRes, meta, relayRes] = await Promise.all([
      api.getWorkspace(),
      api.getUIPrefs().catch(() => DEFAULT_PREFS),
      skipDesktopOnly ? Promise.resolve(DEFAULT_DESKTOP_SETTINGS) : api.getDesktopSettings().catch(() => DEFAULT_DESKTOP_SETTINGS),
      skipDesktopOnly ? Promise.resolve(null) : api.getVaults().catch(() => null),
      api.getMeta().catch(() => null),
      api.getRelayStatus().catch(() => null),
    ]);
    setWorkspace(ws);
    setPrefs({ ...DEFAULT_PREFS, ...loadedPrefs });
    if (!skipDesktopOnly) {
      setDesktopSettings({ ...DEFAULT_DESKTOP_SETTINGS, ...ds });
      if (vaultsRes) setVaults(vaultsRes);
    }
    setRelayStatus(relayRes);
    if (meta) {
      setDataDir(meta.data_dir);
      setVersion(meta.version);
    }
    setReady(true);
  }, []);

  useEffect(() => {
    if (!workspace) return;
    onSnapshotChangeRef.current?.({ workspace, prefs, version });
  }, [prefs, version, workspace]);

  const switchVault = useCallback(
    async (dir: string) => {
      try {
        await apiRef.current.recordVault(dir, true);
        if (window.moteDesktop) {
          const res = await window.moteDesktop.switchVault(dir);
          apiRef.current.setBaseUrl(res.apiBaseUrl);
          if (res.apiToken) apiRef.current.setToken(res.apiToken);
          setDataDir(res.dataDir);
        }
        noteCacheRef.current.clear();
        inflightNoteRef.current.clear();
        clearAllViewWarmCaches();
        setNav({ history: [{ kind: 'home' }], idx: 0 });
        setSplitRoute(null);
        await loadAllFromSidecar();
        pushToast({ kind: 'success', message: `Switched vault to ${dir}` });
      } catch (err) {
        pushToast({ kind: 'error', message: `Switch vault failed: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [loadAllFromSidecar, pushToast],
  );

  // Bootstrap sidecar connection + SSE subscription
  useEffect(() => {
    let unsubSSE: (() => void) | null = null;
    let refreshTimer: ReturnType<typeof setTimeout> | null = null;
    let cancelled = false;

    const connectSSE = () => {
      unsubSSE?.();
      unsubSSE = apiRef.current.subscribeEvents((ev) => {
        if (cancelled) return;
        setLastEvent(ev);
        setSseTick((t) => t + 1);
        if (ev.entity === 'desktop' && ev.action === 'open_url' && ev.id) {
          openDeepLink(ev.id);
          return;
        }
        if (ev.entity === 'workspace' && typeof ev.id === 'string' && ev.id.startsWith('sync:conflict:')) {
          const parts = ev.id.split(':');
          const count = Number(parts[2] || '1');
          const firstNoteId = (parts[3] || '').split(',')[0];
          pushToast({
            kind: 'undo',
            message: `Sync saved ${count} conflict ${count === 1 ? 'copy' : 'copies'} in Version History`,
            onUndo: firstNoteId ? () => navigate({ kind: 'note', noteId: firstNoteId }) : undefined,
          });
        }
        if (ev.entity === 'ui_prefs') {
          void apiRef.current.getUIPrefs().then((p) => setPrefs((cur) => ({ ...cur, ...p }))).catch(() => {});
          return;
        }
        if (ev.entity === 'desktop_settings') {
          if (!isNonElectronHost()) {
            void apiRef.current.getDesktopSettings().then(setDesktopSettings).catch(() => {});
          }
          return;
        }
        if (ev.entity === 'relay') {
          void apiRef.current.getRelayStatus().then(setRelayStatus).catch(() => {});
          return;
        }
        if (ev.entity === 'workspace' && ev.action === 'sync') {
          void apiRef.current.getRelayStatus().then(setRelayStatus).catch(() => {});
        }
        if (ev.entity === 'note') {
          if (ev.id) noteCacheRef.current.delete(ev.id);
          clearWarmInboxCache();
          clearWarmNoteRefsCache();
          clearWarmGraphCache();
          clearWarmSkillsCache();
        } else if (ev.entity === 'whiteboard') {
          clearWarmWhiteboardCache();
          clearWarmGraphCache();
        } else if (ev.entity === 'template') {
          clearWarmCollectionTemplatesCache();
        } else if (ev.entity === 'database' || ev.entity === 'folder') {
          clearWarmInboxCache();
          clearWarmGraphCache();
        } else if (ev.entity === 'workspace') {
          clearAllViewWarmCaches();
        }
        if (refreshTimer) clearTimeout(refreshTimer);
        refreshTimer = setTimeout(() => {
          void apiRef.current.getWorkspace().then(setWorkspace).catch(() => {});
        }, 90);
      });
    };

    (async () => {
      try {
        if (typeof window.moteDesktop?.getBootstrap === 'function') {
          const boot = await window.moteDesktop.getBootstrap();
          if (!apiBaseUrl && boot.apiBaseUrl) {
            apiRef.current.setBaseUrl(boot.apiBaseUrl);
          }
          if (!apiToken && boot.apiToken) {
            apiRef.current.setToken(boot.apiToken);
          }
          setDataDir(boot.dataDir);
          if (!initialHydrationRef.current?.version && boot.version) {
            setVersion(boot.version);
          }
        }
        const hydrated = initialHydrationRef.current;
        if (hydrated) {
          if (!cancelled) {
            connectSSE();
            requestAnimationFrame(() => {
              window.moteDesktop?.reportRendererReady({
                firstPaintMs: Math.round(performance.now()),
                route: 'main',
              });
            });
          }
          if (hydrated.revalidate) {
            try {
              const fresh = await hydrated.revalidate;
              if (!cancelled && fresh) {
                setWorkspace(fresh.workspace);
                if (fresh.prefs) setPrefs((cur) => ({ ...cur, ...fresh.prefs }));
                if (fresh.version) setVersion(fresh.version);
              }
            } catch {
              if (!cancelled) {
                await loadAllFromSidecar();
              }
            }
          } else {
            await loadAllFromSidecar();
          }
        } else {
          await loadAllFromSidecar();
          if (!cancelled) {
            connectSSE();
            requestAnimationFrame(() => {
              window.moteDesktop?.reportRendererReady({
                firstPaintMs: Math.round(performance.now()),
                route: 'main',
              });
            });
          }
        }
      } catch (err) {
        if (!cancelled) {
          setReady(true);
          pushToast({
            kind: 'error',
            message: `Cannot reach Mote backend: ${err instanceof Error ? err.message : String(err)}`,
          });
        }
      }
    })();

    const offDeepLink = window.moteDesktop?.onDeepLink((url) => openDeepLink(url));
    const offVault = window.moteDesktop?.onVaultSwitched(({ apiBaseUrl, apiToken, dataDir: nextDir }) => {
      apiRef.current.setBaseUrl(apiBaseUrl);
      if (apiToken) apiRef.current.setToken(apiToken);
      setDataDir(nextDir);
      noteCacheRef.current.clear();
      inflightNoteRef.current.clear();
      clearAllViewWarmCaches();
      connectSSE();
      void loadAllFromSidecar();
    });

    return () => {
      cancelled = true;
      if (refreshTimer) clearTimeout(refreshTimer);
      unsubSSE?.();
      offDeepLink?.();
      offVault?.();
    };
  }, [loadAllFromSidecar, openDeepLink, pushToast]);

  // Gentle background update check after startup (respects Go's 6-hour cooldown & MOTE_NO_UPDATE_CHECK).
  const autoCheckedRef = useRef(false);
  useEffect(() => {
    if (!ready || autoCheckedRef.current || !desktopSettings.auto_check_updates || !window.moteDesktop?.isElectron) {
      return;
    }
    autoCheckedRef.current = true;
    const timer = window.setTimeout(() => {
      void apiRef.current.checkForUpdates({ auto: true }).catch(() => {});
    }, 4000);
    return () => window.clearTimeout(timer);
  }, [ready, desktopSettings.auto_check_updates]);

  const createAndOpenNote = useCallback(
    async (opts?: { folderId?: string | null; title?: string; databaseId?: string | null }) => {
      try {
        const created = await apiRef.current.createNote({
          title: opts?.title ?? '',
          folder_id: opts?.folderId ?? null,
          database_id: opts?.databaseId ?? null,
        });
        await refreshWorkspace();
        navigate({ kind: 'note', noteId: created.id });
      } catch (err) {
        pushToast({ kind: 'error', message: `Create note failed: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [navigate, pushToast, refreshWorkspace],
  );

  const createAndOpenCollection = useCallback(
    async (opts?: { folderId?: string | null; name?: string }) => {
      try {
        const created = await apiRef.current.createCollection({
          name: opts?.name || 'Untitled Collection',
          folder_id: opts?.folderId ?? null,
        });
        await refreshWorkspace();
        navigate({ kind: 'collection', collectionId: created.id });
      } catch (err) {
        pushToast({ kind: 'error', message: `Create collection failed: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [navigate, pushToast, refreshWorkspace],
  );

  const createAndOpenWhiteboard = useCallback(
    async (opts?: { folderId?: string | null; title?: string }) => {
      try {
        const created = await apiRef.current.createWhiteboard({
          title: opts?.title || 'Untitled Canvas',
          folder_id: opts?.folderId ?? null,
        });
        await refreshWorkspace();
        navigate({ kind: 'whiteboard', whiteboardId: created.id });
      } catch (err) {
        pushToast({ kind: 'error', message: `Create canvas failed: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [navigate, pushToast, refreshWorkspace],
  );

  // Expose lightweight benchmark hook on window for automated real-Electron perf benchmarking
  useEffect(() => {
    const pct = (arr: number[], p: number) => {
      if (arr.length === 0) return 0;
      const sorted = [...arr].sort((a, b) => a - b);
      const idx = Math.min(sorted.length - 1, Math.floor((p / 100) * sorted.length));
      return Number(sorted[idx].toFixed(2));
    };

    window.__moteBench = {
      navigate: (r) => navigate(r),
      getState: () => ({
        route,
        noteCount: workspace?.notes.filter((n) => !n.deleted_at).length ?? 0,
        collectionCount: workspace?.databases.filter((d) => !d.deleted_at).length ?? 0,
        whiteboardCount: workspace?.whiteboards.filter((w) => !w.deleted_at && !w.is_embedded).length ?? 0,
      }),
      measureScroll: async (selector = '[data-mote-scroll="primary"]', steps = 120) => {
        const el = document.querySelector<HTMLElement>(selector) || document.documentElement;
        const maxScroll = Math.max(400, el.scrollHeight - el.clientHeight);
        const frameDeltas: number[] = [];
        const start = performance.now();
        let prev = start;
        el.scrollTop = 0;

        for (let i = 1; i <= steps; i++) {
          await new Promise<void>((resolve) => {
            requestAnimationFrame((ts) => {
              frameDeltas.push(ts - prev);
              prev = ts;
              const progress = i <= steps / 2 ? i / (steps / 2) : (steps - i) / (steps / 2);
              el.scrollTop = Math.round(progress * maxScroll);
              resolve();
            });
          });
        }
        const durationMs = performance.now() - start;
        return {
          frames: frameDeltas.length,
          durationMs: Number(durationMs.toFixed(1)),
          avgFps: Number(((frameDeltas.length / durationMs) * 1000).toFixed(1)),
          p50FrameMs: pct(frameDeltas, 50),
          p95FrameMs: pct(frameDeltas, 95),
          p99FrameMs: pct(frameDeltas, 99),
          droppedFramesOver16ms: frameDeltas.filter((d) => d > 16.7).length,
          droppedFramesOver33ms: frameDeltas.filter((d) => d > 33.3).length,
        };
      },
      measureCanvasPan: async (steps = 90) => {
        const svg = document.querySelector<SVGSVGElement>('svg');
        const frameDeltas: number[] = [];
        let last = performance.now();
        const start = last;
        for (let i = 0; i < steps; i++) {
          await new Promise<void>((resolve) => {
            requestAnimationFrame((now) => {
              frameDeltas.push(now - last);
              last = now;
              if (svg) {
                const zoomStep = i % 15 === 0;
                svg.dispatchEvent(
                  new WheelEvent('wheel', {
                    deltaX: zoomStep ? 0 : 14,
                    deltaY: zoomStep ? -18 : 8,
                    ctrlKey: zoomStep,
                    clientX: 480,
                    clientY: 360,
                    cancelable: true,
                    bubbles: true,
                  }),
                );
              }
              resolve();
            });
          });
        }
        const durationMs = performance.now() - start;
        return {
          frames: frameDeltas.length,
          durationMs: Number(durationMs.toFixed(1)),
          avgFps: Number(((frameDeltas.length / durationMs) * 1000).toFixed(1)),
          p50FrameMs: pct(frameDeltas, 50),
          p95FrameMs: pct(frameDeltas, 95),
          p99FrameMs: pct(frameDeltas, 99),
          droppedFramesOver16ms: frameDeltas.filter((d) => d > 16.7).length,
          droppedFramesOver33ms: frameDeltas.filter((d) => d > 33.3).length,
        };
      },
      measureNoteSwitches: async (noteIds) => {
        const runPass = async (ids: string[]) => {
          const times: number[] = [];
          for (const id of ids) {
            const t0 = performance.now();
            navigate({ kind: 'note', noteId: id });
            for (let frame = 0; frame < 60; frame++) {
              await new Promise<void>((r) => requestAnimationFrame(() => r()));
              const activeEl = document.querySelector<HTMLElement>('[data-active-note-id]');
              if (activeEl?.dataset.activeNoteId === id) break;
            }
            times.push(performance.now() - t0);
          }
          const avg = times.reduce((a, b) => a + b, 0) / Math.max(1, times.length);
          return {
            count: times.length,
            avgMs: Number(avg.toFixed(2)),
            p50Ms: pct(times, 50),
            p95Ms: pct(times, 95),
          };
        };

        // Pass 1: Cold uncached switches (clear LRU so every switch fetches over loopback HTTP)
        noteCacheRef.current.clear();
        const cold = await runPass(noteIds);
        // Pass 2: Warm switches (LRU / hover-prefetched hit — zero HTTP wait)
        const warm = await runPass([...noteIds].reverse());
        return {
          ...cold,
          warmAvgMs: warm.avgMs,
          warmP50Ms: warm.p50Ms,
          warmP95Ms: warm.p95Ms,
        };
      },
      measureTyping: async (chars = 60) => {
        const editorEl = document.querySelector<HTMLElement>('.ProseMirror');
        const times: number[] = [];
        if (editorEl) {
          editorEl.focus();
          for (let i = 0; i < chars; i++) {
            const t0 = performance.now();
            document.execCommand('insertText', false, i % 10 === 9 ? ' ' : 'a');
            await new Promise<void>((r) => requestAnimationFrame(() => r()));
            times.push(performance.now() - t0);
          }
        }
        const avg = times.reduce((a, b) => a + b, 0) / Math.max(1, times.length);
        return {
          chars: times.length,
          avgInputToPaintMs: Number(avg.toFixed(2)),
          p95InputToPaintMs: pct(times, 95),
        };
      },
      measureSearch: async (queries) => {
        const times: number[] = [];
        for (const q of queries) {
          const t0 = performance.now();
          await apiRef.current.search(q, { mode: 'hybrid', limit: 20 });
          times.push(performance.now() - t0);
        }
        const avg = times.reduce((a, b) => a + b, 0) / Math.max(1, times.length);
        return {
          queries: times.length,
          avgMs: Number(avg.toFixed(2)),
          p95Ms: pct(times, 95),
        };
      },
    };
  }, [navigate, route, workspace]);

  const value: WorkspaceContextValue = {
    api: apiRef.current,
    ready,
    dataDir,
    version,
    workspace,
    prefs,
    desktopSettings,
    vaults,
    relayStatus,
    pendingRelayPair,
    isDark,
    route,
    splitRoute,
    canGoBack: nav.idx > 0,
    canGoForward: nav.idx < nav.history.length - 1,
    commandPaletteOpen,
    commandPaletteInitial,
    shortcutsOpen,
    lintModalOpen,
    toasts,
    sseTick,
    lastEvent,
    navigate,
    closeSplit,
    toggleSplit,
    swapSplitPanes,
    promoteSplitToPrimary,
    goBack,
    goForward,
    refreshWorkspace,
    refreshRelayStatus,
    clearPendingRelayPair,
    updatePrefs,
    updateDesktopSettings,
    switchVault,
    openDeepLink,
    setCommandPaletteOpen,
    setShortcutsOpen,
    setLintModalOpen,
    pushToast,
    dismissToast,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
    getNoteCached,
    setNoteCached,
    prefetchNote,
  };

  return <WorkspaceContext.Provider value={value}>{children}</WorkspaceContext.Provider>;
}

export function useWorkspace(): WorkspaceContextValue {
  const ctx = useContext(WorkspaceContext);
  if (!ctx) throw new Error('useWorkspace must be used inside WorkspaceProvider');
  return ctx;
}

export function useOptionalWorkspace(): WorkspaceContextValue | null {
  return useContext(WorkspaceContext);
}

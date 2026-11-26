import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { CommandSearchModal } from './components/CommandSearchModal';
import { DatabaseView } from './components/DatabaseView';
import { InboxView } from './components/InboxView';
import { InstanceConflictModal } from './components/InstanceConflictModal';
import { MobileBottomBar, MobileFoldersHub, type MobileTab } from './components/MobileNav';
import { NoteCanvas } from './components/NoteCanvas';
import { NoteListView } from './components/NoteListView';
import { SettingsModal, type SettingsTab } from './components/SettingsModal';
import { Sidebar } from './components/Sidebar';
import { ToastHost } from './components/ToastHost';
import { TrashView } from './components/TrashView';
import type { NavTarget } from './components/types';
import { SYS_DEFAULT_DATABASE_ID } from './core';
import type { FolderRecord, MoteDB } from './db';
import {
  MoteContext,
  createMoteServices,
  type MoteContextValue,
  type MoteServices,
  type ToastItem,
} from './hooks/moteContext';
import { usePreferences } from './hooks/usePreferences';
import { useWorkspaceData } from './hooks/useWorkspaceData';
import type { InstanceConflictInfo, PushWarning, SyncStatusSnapshot } from './sync';

export interface AppProps {
  /** Optional custom Dexie DB instance (used in tests for full isolation). */
  db?: MoteDB;
}

export function App({ db }: AppProps = {}) {
  const { prefs, updatePrefs, toggleSidebar } = usePreferences();

  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const toastCounterRef = useRef(0);

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  const pushToast = useCallback(
    (toast: Omit<ToastItem, 'id'>) => {
      const id = `toast-${++toastCounterRef.current}`;
      setToasts((prev) => [...prev.slice(-3), { ...toast, id }]);
      setTimeout(() => {
        setToasts((prev) => prev.filter((t) => t.id !== id));
      }, 4500);
    },
    [],
  );

  const [conflictInfo, setConflictInfo] = useState<InstanceConflictInfo | null>(null);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('appearance');

  const servicesRef = useRef<MoteServices | null>(null);
  const servicesDbRef = useRef<MoteDB | undefined>(db);

  if (!servicesRef.current || servicesDbRef.current !== db) {
    servicesRef.current?.destroy();
    servicesDbRef.current = db;
    servicesRef.current = createMoteServices({
      db,
      onInstanceConflict: (info) => setConflictInfo(info),
      onWarnings: (warnings: PushWarning[]) => {
        for (const w of warnings) {
          if (w.code === 'folder_cycle_detached') {
            pushToast({
              tone: 'warning',
              title: '检测到目录循环移动，已自动理顺层级',
              description: w.folder_id
                ? `相关目录（${w.folder_id.slice(0, 8)}）已安全挂回顶层，未丢失任何笔记。`
                : '相关目录已安全挂回顶层，未丢失任何笔记。',
            });
          } else {
            pushToast({
              tone: 'warning',
              title: `同步提示：${w.code}`,
            });
          }
        }
      },
      onNoteRevived: () => {
        pushToast({
          tone: 'info',
          title: '有笔记因并发编辑已自动恢复',
          description: '遵循编辑优先策略，避免丢失较新的修改。',
        });
      },
      onAuthRequired: () => {
        setSettingsTab('sync');
        setSettingsOpen(true);
        pushToast({
          tone: 'warning',
          title: '同步需要认证令牌',
          description: '请在同步设置中填写 Sync Token。',
        });
      },
    });
  }

  const services = servicesRef.current;

  const [syncStatus, setSyncStatus] = useState<SyncStatusSnapshot>(() =>
    services.syncEngine.getStatus(),
  );
  const [serverUrl, setServerUrl] = useState('');
  const [deviceId, setDeviceId] = useState('');

  // Initialize local repository & auto-start sync only if a server_url was configured
  useEffect(() => {
    let active = true;
    const unsub = services.syncEngine.onStatusChange((snap) => {
      if (active) setSyncStatus(snap);
    });

    void (async () => {
      try {
        await services.repo.init();
        const [devId, savedUrl] = await Promise.all([
          services.repo.getDeviceId(),
          services.repo.getSyncMeta('server_url'),
        ]);
        if (!active) return;
        setDeviceId(devId);
        if (savedUrl) {
          setServerUrl(savedUrl);
          services.apiClient.setBaseUrl(savedUrl);
          services.syncEngine.start();
        }
      } catch {
        // Ignore teardown errors if DB was closed during unmount
      }
    })();

    return () => {
      active = false;
      unsub();
      services.syncEngine.stop();
    };
  }, [services]);

  const connectServer = useCallback(
    async (url: string, authToken?: string) => {
      const normalized = url.trim().replace(/\/+$/, '');
      await services.repo.setSyncMeta('server_url', normalized);
      if (authToken) {
        await services.repo.setSyncMeta('auth_token', authToken);
      }
      services.apiClient.setBaseUrl(normalized);
      setServerUrl(normalized);
      services.syncEngine.stop();
      services.syncEngine.start();
      await services.syncEngine.syncOnce();
    },
    [services],
  );

  const disconnectServer = useCallback(async () => {
    services.syncEngine.stop();
    await services.repo.deleteSyncMeta('server_url');
    await services.repo.deleteSyncMeta('auth_token');
    services.apiClient.setBaseUrl('');
    setServerUrl('');
  }, [services]);

  const triggerSync = useCallback(async () => {
    if (!serverUrl) return;
    await services.syncEngine.syncOnce();
  }, [services, serverUrl]);

  const onCycleDetected = useCallback(
    (folderIds: readonly string[], folderById: Map<string, FolderRecord>) => {
      const names = folderIds
        .map((id) => folderById.get(id)?.name)
        .filter((s): s is string => Boolean(s));
      pushToast({
        tone: 'warning',
        title: '检测到目录循环引用，已自动解除',
        description:
          names.length > 0
            ? `目录「${names.join('、')}」已安全展示在顶层，内部笔记完好无损。`
            : '相关目录已安全展示在顶层，内部笔记完好无损。',
      });
    },
    [pushToast],
  );

  const workspace = useWorkspaceData(services, onCycleDetected);

  // Navigation state: defaults to Inbox ('随手记')!
  const [navTarget, setNavTarget] = useState<NavTarget>({ kind: 'inbox' });
  const [activeNoteId, setActiveNoteId] = useState<string | null>(null);
  const [searchOpen, setSearchOpen] = useState(false);
  const [mobileDrawerOpen, setMobileDrawerOpen] = useState(false);
  const [mobileFoldersHubOpen, setMobileFoldersHubOpen] = useState(false);
  const [focusComposerSignal, setFocusComposerSignal] = useState(0);

  // If database gets explicitly hidden while viewing database, safely return to Inbox
  const hadDatabaseRef = useRef(false);
  useEffect(() => {
    const hasDb = Boolean(workspace.defaultDatabase);
    if (hadDatabaseRef.current && !hasDb && navTarget.kind === 'database') {
      setNavTarget({ kind: 'inbox' });
    }
    hadDatabaseRef.current = hasDb;
  }, [workspace.defaultDatabase, navTarget.kind]);

  // Global keyboard shortcuts: Cmd/Ctrl+K (Search), Cmd/Ctrl+\ (Focus mode sidebar toggle)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      const mod = e.metaKey || e.ctrlKey;
      if (mod && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setSearchOpen((v) => !v);
      } else if (mod && e.key === '\\') {
        e.preventDefault();
        toggleSidebar();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [toggleSidebar]);

  const handleNavigate = useCallback((target: NavTarget) => {
    setNavTarget(target);
    setActiveNoteId(null);
    setMobileFoldersHubOpen(false);
  }, []);

  const handleOpenNote = useCallback((noteId: string) => {
    setActiveNoteId(noteId);
    setMobileFoldersHubOpen(false);
  }, []);

  const handleOpenSettings = useCallback((tab: SettingsTab = 'appearance') => {
    setSettingsTab(tab);
    setSettingsOpen(true);
  }, []);

  const handleQuickCreateNote = useCallback(async () => {
    if (navTarget.kind === 'folder') {
      const created = await services.repo.createNote({ folder_id: navTarget.folderId });
      setActiveNoteId(created.id);
      return;
    }
    if (navTarget.kind === 'database' && workspace.defaultDatabase) {
      const created = await services.repo.createNote({ database_id: SYS_DEFAULT_DATABASE_ID });
      setActiveNoteId(created.id);
      return;
    }
    setNavTarget({ kind: 'inbox' });
    setActiveNoteId(null);
    setMobileFoldersHubOpen(false);
    setFocusComposerSignal((s) => s + 1);
  }, [navTarget, services.repo, workspace.defaultDatabase]);

  const contextValue = useMemo<MoteContextValue>(
    () => ({
      services,
      syncStatus,
      serverUrl,
      isConnected: serverUrl.length > 0,
      deviceId,
      connectServer,
      disconnectServer,
      triggerSync,
      pushToast,
      dismissToast,
    }),
    [
      services,
      syncStatus,
      serverUrl,
      deviceId,
      connectServer,
      disconnectServer,
      triggerSync,
      pushToast,
      dismissToast,
    ],
  );

  const mobileTab: MobileTab =
    mobileFoldersHubOpen || navTarget.kind !== 'inbox' ? 'folders' : 'inbox';

  const renderMainPane = () => {
    if (activeNoteId) {
      return (
        <NoteCanvas
          noteId={activeNoteId}
          workspace={workspace}
          sidebarCollapsed={prefs.sidebarCollapsed}
          onExpandSidebar={toggleSidebar}
          onBack={() => setActiveNoteId(null)}
          onOpenSyncSettings={() => handleOpenSettings('sync')}
        />
      );
    }

    if (mobileFoldersHubOpen) {
      return (
        <MobileFoldersHub
          workspace={workspace}
          onNavigate={handleNavigate}
          onOpenNote={handleOpenNote}
          onOpenSettings={() => handleOpenSettings('appearance')}
        />
      );
    }

    switch (navTarget.kind) {
      case 'inbox':
        return (
          <InboxView
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            onExpandSidebar={toggleSidebar}
            onOpenMobileMenu={() => setMobileDrawerOpen(true)}
            onOpenNote={handleOpenNote}
            focusComposerSignal={focusComposerSignal}
          />
        );
      case 'all':
      case 'pinned':
      case 'folder':
      case 'tag':
        return (
          <NoteListView
            navTarget={navTarget}
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            onExpandSidebar={toggleSidebar}
            onOpenMobileMenu={() => setMobileDrawerOpen(true)}
            onNavigate={handleNavigate}
            onOpenNote={handleOpenNote}
          />
        );
      case 'database':
        return (
          <DatabaseView
            activeViewId={navTarget.viewId}
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            onExpandSidebar={toggleSidebar}
            onOpenMobileMenu={() => setMobileDrawerOpen(true)}
            onNavigate={handleNavigate}
            onOpenNote={handleOpenNote}
          />
        );
      case 'trash':
        return (
          <TrashView
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            onExpandSidebar={toggleSidebar}
            onOpenMobileMenu={() => setMobileDrawerOpen(true)}
            onOpenNote={handleOpenNote}
          />
        );
    }
  };

  return (
    <MoteContext.Provider value={contextValue}>
      <div className="flex h-dvh w-full overflow-hidden bg-[var(--bg-sidebar)] text-[var(--text-primary)]">
        {/* Left frameless sidebar (collapsible via Cmd+\ into Focus Mode) */}
        {!prefs.sidebarCollapsed && (
          <Sidebar
            workspace={workspace}
            navTarget={navTarget}
            activeNoteId={activeNoteId}
            onNavigate={handleNavigate}
            onCollapse={toggleSidebar}
            onOpenSearch={() => setSearchOpen(true)}
            onOpenSettings={handleOpenSettings}
            onQuickCreateNote={() => void handleQuickCreateNote()}
            mobileOpen={mobileDrawerOpen}
            onCloseMobile={() => setMobileDrawerOpen(false)}
          />
        )}

        {/* Mobile Drawer stays accessible even if desktop sidebarCollapsed is true */}
        {prefs.sidebarCollapsed && mobileDrawerOpen && (
          <Sidebar
            workspace={workspace}
            navTarget={navTarget}
            activeNoteId={activeNoteId}
            onNavigate={handleNavigate}
            onCollapse={toggleSidebar}
            onOpenSearch={() => setSearchOpen(true)}
            onOpenSettings={handleOpenSettings}
            onQuickCreateNote={() => void handleQuickCreateNote()}
            mobileOpen={mobileDrawerOpen}
            onCloseMobile={() => setMobileDrawerOpen(false)}
          />
        )}

        {/* Right pure paper main workspace flush to top/right/bottom */}
        <main className="mote-paper relative flex min-w-0 flex-1 flex-col overflow-hidden">
          {renderMainPane()}
        </main>

        {/* Mobile fixed bottom navigation (hidden inside full-screen NoteCanvas) */}
        {!activeNoteId && (
          <MobileBottomBar
            activeTab={mobileTab}
            onSelectInbox={() => {
              setMobileFoldersHubOpen(false);
              setNavTarget({ kind: 'inbox' });
            }}
            onSelectFolders={() => {
              setActiveNoteId(null);
              setMobileFoldersHubOpen(true);
            }}
            onOpenSearch={() => setSearchOpen(true)}
            onFloatingPlus={() => void handleQuickCreateNote()}
          />
        )}

        {/* Modals & Toasts */}
        <CommandSearchModal
          open={searchOpen}
          workspace={workspace}
          onClose={() => setSearchOpen(false)}
          onSelectNote={handleOpenNote}
        />

        <SettingsModal
          open={settingsOpen}
          initialTab={settingsTab}
          workspace={workspace}
          prefs={prefs}
          onUpdatePrefs={updatePrefs}
          onClose={() => setSettingsOpen(false)}
          onNavigateDatabase={() => handleNavigate({ kind: 'database' })}
        />

        <InstanceConflictModal
          conflict={conflictInfo}
          onResolved={() => setConflictInfo(null)}
        />

        <ToastHost toasts={toasts} onDismiss={dismissToast} />
      </div>
    </MoteContext.Provider>
  );
}

export default App;

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { DEFAULT_DESKTOP_SETTINGS, defaultApiClient, type MoteApi } from './api/client';
import { CommandSearchModal } from './components/CommandSearchModal';
import { DatabaseView } from './components/DatabaseView';
import { DocumentsHomeView } from './components/DocumentsHomeView';
import { NoteCanvas } from './components/NoteCanvas';
import { SettingsModal, type SettingsTab } from './components/SettingsModal';
import { ShortcutsModal } from './components/ShortcutsModal';
import { Sidebar } from './components/Sidebar';
import { TemplatesView } from './components/TemplatesView';
import { ToastHost } from './components/ToastHost';
import { TrashView } from './components/TrashView';
import { WhiteboardWorkspaceView } from './components/WhiteboardWorkspaceView';
import { WhiteboardsView } from './components/WhiteboardsView';
import type { InstantiateTemplateOptions, NavTarget } from './components/types';
import type { NavHistoryButtonsProps } from './components/ui/NavHistoryButtons';
import {
  SYS_DEFAULT_DATABASE_ID,
  loadRecentNoteIds,
  pushRecentNoteId,
  saveRecentNoteIds,
  type DesktopSettings,
  type DesktopSettingsPatch,
  type ServerChangeEvent,
  type ServerMeta,
  type WorkspaceSnapshot,
} from './core';
import { MoteContext, type MoteContextValue, type ToastItem } from './hooks/moteContext';
import {
  useNavigationHistory,
  type NavigationHistoryEntry,
} from './hooks/useNavigationHistory';
import { usePreferences } from './hooks/usePreferences';
import { useWorkspaceData } from './hooks/useWorkspaceData';

export interface AppProps {
  /** Optional custom API client (used in unit tests for clean isolation). */
  api?: MoteApi;
  /** Optional query string override (e.g. '?quicknote=1&desktop=1' in tests). */
  initialSearch?: string;
}

export function App({ api = defaultApiClient, initialSearch }: AppProps = {}) {
  const urlFlags = useMemo(() => {
    const search =
      initialSearch ?? (typeof window !== 'undefined' ? window.location.search : '');
    const params = new URLSearchParams(search);
    return {
      isDesktop: params.get('desktop') === '1',
      isQuickNote: params.get('quicknote') === '1',
    };
  }, [initialSearch]);

  const { prefs, updatePrefs, toggleSidebar } = usePreferences();

  const [snapshot, setSnapshot] = useState<WorkspaceSnapshot | null>(null);
  const [meta, setMeta] = useState<ServerMeta | null>(null);
  const [desktopSettings, setDesktopSettings] = useState<DesktopSettings>(
    DEFAULT_DESKTOP_SETTINGS,
  );
  const [lastEvent, setLastEvent] = useState<ServerChangeEvent | null>(null);
  const [eventVersion, setEventVersion] = useState(0);

  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const toastCounterRef = useRef(0);

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  const pushToast = useCallback((toast: Omit<ToastItem, 'id'>) => {
    const id = `toast-${++toastCounterRef.current}`;
    setToasts((prev) => [...prev.slice(-3), { ...toast, id }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 4200);
  }, []);

  // Track recent local note writes so SSE echoes from our own saves don't overwrite the active editor
  const localWriteTimestampsRef = useRef<Map<string, number>>(new Map());
  const markLocalNoteWrite = useCallback((noteId: string) => {
    localWriteTimestampsRef.current.set(noteId, Date.now());
  }, []);

  const isRecentLocalNoteWrite = useCallback((noteId: string) => {
    const ts = localWriteTimestampsRef.current.get(noteId);
    if (!ts) return false;
    return Date.now() - ts < 1800;
  }, []);

  const localWhiteboardWriteTimestampsRef = useRef<Map<string, number>>(new Map());
  const markLocalWhiteboardWrite = useCallback((whiteboardId: string) => {
    localWhiteboardWriteTimestampsRef.current.set(whiteboardId, Date.now());
  }, []);

  const isRecentLocalWhiteboardWrite = useCallback((whiteboardId: string) => {
    const ts = localWhiteboardWriteTimestampsRef.current.get(whiteboardId);
    if (!ts) return false;
    return Date.now() - ts < 1800;
  }, []);

  // Desktop settings fetch & patch
  const refreshDesktopSettings = useCallback(async (): Promise<DesktopSettings | void> => {
    try {
      const next = await api.getDesktopSettings();
      setDesktopSettings(next);
      return next;
    } catch {
      // Keep last known defaults on transient/offline error
    }
  }, [api]);

  const updateDesktopSettings = useCallback(
    async (patch: DesktopSettingsPatch): Promise<DesktopSettings> => {
      const updated = await api.patchDesktopSettings(patch);
      setDesktopSettings(updated);
      return updated;
    },
    [api],
  );

  // Coalesced workspace refresh
  const refreshInFlightRef = useRef<Promise<void> | null>(null);
  const refreshQueuedRef = useRef(false);

  const refreshWorkspace = useCallback(async () => {
    if (refreshInFlightRef.current) {
      refreshQueuedRef.current = true;
      return refreshInFlightRef.current;
    }

    const run = (async () => {
      try {
        const [next, allBoards] = await Promise.all([
          api.getWorkspace(),
          api
            .listWhiteboards({ includeDeleted: true, includeEmbedded: false })
            .catch(() => null),
        ]);
        if (allBoards && allBoards.length > 0) {
          const byId = new Map((next.whiteboards ?? []).map((wb) => [wb.id, wb]));
          for (const wb of allBoards) {
            if (!byId.has(wb.id)) {
              byId.set(wb.id, wb);
            }
          }
          next.whiteboards = Array.from(byId.values());
        }
        setSnapshot(next);
      } catch {
        // Keep last known snapshot on transient local error
      } finally {
        refreshInFlightRef.current = null;
        if (refreshQueuedRef.current) {
          refreshQueuedRef.current = false;
          void refreshWorkspace();
        }
      }
    })();

    refreshInFlightRef.current = run;
    return run;
  }, [api]);

  // Initial load + SSE subscription (/api/v1/events)
  useEffect(() => {
    let active = true;
    void refreshWorkspace();
    void refreshDesktopSettings();
    void api
      .getMeta()
      .then((m) => {
        if (active) setMeta(m);
      })
      .catch(() => {
        // Ignore if meta endpoint isn't available yet
      });

    let sseTimer: ReturnType<typeof setTimeout> | null = null;
    const unsubscribe = api.subscribeEvents((ev) => {
      if (!active) return;
      setLastEvent(ev);
      setEventVersion((v) => v + 1);
      if (ev.entity === 'desktop_settings') {
        void refreshDesktopSettings();
        return;
      }
      if (sseTimer) clearTimeout(sseTimer);
      sseTimer = setTimeout(() => {
        sseTimer = null;
        void refreshWorkspace();
      }, 60);
    });

    return () => {
      active = false;
      if (sseTimer) clearTimeout(sseTimer);
      unsubscribe();
    };
  }, [api, refreshWorkspace, refreshDesktopSettings]);

  const workspace = useWorkspaceData(snapshot);
  const workspaceRef = useRef(workspace);
  workspaceRef.current = workspace;

  // Navigation & overlay state — default view is 'home' (我的文档), NO InboxView!
  const [navTarget, setNavTarget] = useState<NavTarget>({ kind: 'home' });
  const navTargetRef = useRef<NavTarget>(navTarget);
  navTargetRef.current = navTarget;

  const [activeNoteId, setActiveNoteId] = useState<string | null>(null);
  const [activeWhiteboardId, setActiveWhiteboardId] = useState<string | null>(null);
  const [pendingScrollHeading, setPendingScrollHeading] = useState<{
    noteId: string;
    heading: string;
  } | null>(null);
  const [focusMode, setFocusMode] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>('appearance');
  const [shortcutsOpen, setShortcutsOpen] = useState(false);

  // Persisted recently opened note IDs for empty-state ⌘K (max 8, mote.recentNoteIds)
  const [recentNoteIds, setRecentNoteIds] = useState<string[]>(() => loadRecentNoteIds());
  const recordRecentNote = useCallback((noteId: string) => {
    setRecentNoteIds((prev) => {
      const next = pushRecentNoteId(prev, noteId);
      saveRecentNoteIds(next);
      return next;
    });
  }, []);

  // Navigation history stack (⌘[ / ⌘] / Alt+←/→ / mouse side buttons / topbar ‹ ›)
  const isHistoryEntryValid = useCallback(
    (entry: NavigationHistoryEntry): boolean => {
      if (!workspace.ready) return true;
      if (entry.kind === 'note') {
        return workspace.liveNotes.some((n) => n.id === entry.noteId);
      }
      if (entry.kind === 'whiteboard') {
        return workspace.liveWhiteboards.some((wb) => wb.id === entry.whiteboardId);
      }
      if (entry.navTarget.kind === 'folder') {
        const folder = workspace.folderById.get(entry.navTarget.folderId);
        return Boolean(folder && folder.deleted_at === null);
      }
      if (entry.navTarget.kind === 'database') {
        return Boolean(workspace.defaultDatabase);
      }
      return true;
    },
    [
      workspace.ready,
      workspace.liveNotes,
      workspace.liveWhiteboards,
      workspace.folderById,
      workspace.defaultDatabase,
    ],
  );

  const handleRestoreHistoryEntry = useCallback(
    (entry: NavigationHistoryEntry) => {
      setFocusMode(false);
      setPendingScrollHeading(null);
      setNavTarget(entry.navTarget);
      if (entry.kind === 'note') {
        setActiveWhiteboardId(null);
        setActiveNoteId(entry.noteId);
        recordRecentNote(entry.noteId);
      } else if (entry.kind === 'whiteboard') {
        setActiveNoteId(null);
        setActiveWhiteboardId(entry.whiteboardId);
      } else {
        setActiveNoteId(null);
        setActiveWhiteboardId(null);
      }
    },
    [recordRecentNote],
  );

  const initialHistoryEntry = useMemo<NavigationHistoryEntry>(
    () => ({ kind: 'view', navTarget: { kind: 'home' } }),
    [],
  );

  const navHistory = useNavigationHistory({
    initialEntry: initialHistoryEntry,
    isEntryValid: isHistoryEntryValid,
    onRestoreEntry: handleRestoreHistoryEntry,
    disabled: urlFlags.isQuickNote,
  });

  const historyControls = useMemo<NavHistoryButtonsProps>(
    () => ({
      canGoBack: navHistory.canGoBack,
      canGoForward: navHistory.canGoForward,
      onGoBack: () => {
        navHistory.goBack();
      },
      onGoForward: () => {
        navHistory.goForward();
      },
    }),
    [navHistory.canGoBack, navHistory.canGoForward, navHistory.goBack, navHistory.goForward],
  );

  // Quick Note mode (/?quicknote=1): immediately opens a fresh blank note on pure white paper
  const quickNoteInitRef = useRef(false);
  const createBlankQuickNote = useCallback(async () => {
    try {
      const created = await api.createNote({ title: '' });
      setActiveNoteId(created.id);
      setPendingScrollHeading(null);
      void refreshWorkspace();
    } catch {
      pushToast({ tone: 'error', title: '无法创建随手笔记' });
    }
  }, [api, refreshWorkspace, pushToast]);

  useEffect(() => {
    if (!urlFlags.isQuickNote || quickNoteInitRef.current) return;
    quickNoteInitRef.current = true;
    void createBlankQuickNote();
  }, [urlFlags.isQuickNote, createBlankQuickNote]);

  // If single database is hidden while viewing it, safely return to Home
  const hadDatabaseRef = useRef(false);
  useEffect(() => {
    const hasDb = Boolean(workspace.defaultDatabase);
    if (hadDatabaseRef.current && !hasDb && navTarget.kind === 'database') {
      setNavTarget({ kind: 'home' });
    }
    hadDatabaseRef.current = hasDb;
  }, [workspace.defaultDatabase, navTarget.kind]);

  const handleNavigate = useCallback(
    (target: NavTarget) => {
      setNavTarget(target);
      setActiveNoteId(null);
      setActiveWhiteboardId(null);
      setPendingScrollHeading(null);
      setFocusMode(false);
      navHistory.push({ kind: 'view', navTarget: target });
    },
    [navHistory],
  );

  const handleOpenNote = useCallback(
    (noteId: string, opts?: { heading?: string | null }) => {
      const cleanHeading = opts?.heading?.trim() || null;
      setActiveWhiteboardId(null);
      setActiveNoteId(noteId);
      setPendingScrollHeading(cleanHeading ? { noteId, heading: cleanHeading } : null);
      const existing = workspaceRef.current.notes.find((n) => n.id === noteId);
      if (!existing || existing.deleted_at === null) {
        recordRecentNote(noteId);
      }
      navHistory.push({ kind: 'note', noteId, navTarget: navTargetRef.current });
    },
    [recordRecentNote, navHistory],
  );

  const handleOpenWhiteboard = useCallback(
    (whiteboardId: string) => {
      setActiveNoteId(null);
      setPendingScrollHeading(null);
      setFocusMode(false);
      setActiveWhiteboardId(whiteboardId);
      navHistory.push({ kind: 'whiteboard', whiteboardId, navTarget: navTargetRef.current });
    },
    [navHistory],
  );

  const handleCreateWhiteboard = useCallback(
    async (opts?: { folderId?: string | null; title?: string }) => {
      try {
        const folderId =
          opts?.folderId !== undefined
            ? opts.folderId
            : navTarget.kind === 'folder'
              ? navTarget.folderId
              : null;
        const created = await api.createWhiteboard({
          title: opts?.title ?? '未命名白板',
          folder_id: folderId,
          is_embedded: false,
        });
        const nextNav: NavTarget = folderId
          ? { kind: 'folder', folderId }
          : { kind: 'whiteboards' };
        setNavTarget(nextNav);
        setActiveNoteId(null);
        setPendingScrollHeading(null);
        setFocusMode(false);
        setActiveWhiteboardId(created.id);
        navHistory.push({ kind: 'whiteboard', whiteboardId: created.id, navTarget: nextNav });
        void refreshWorkspace();
      } catch (err) {
        pushToast({
          tone: 'error',
          title: '创建白板失败',
          description: err instanceof Error ? err.message : undefined,
        });
      }
    },
    [api, navTarget, navHistory, refreshWorkspace, pushToast],
  );

  const handleConsumeScrollToHeading = useCallback(() => {
    setPendingScrollHeading(null);
  }, []);

  const handleOpenSettings = useCallback((tab: SettingsTab = 'appearance') => {
    setSettingsTab(tab);
    setSettingsOpen(true);
  }, []);

  // Zero-pressure blank note creation: immediately opens pure white paper, no modal!
  const handleCreateBlankNote = useCallback(
    async (opts?: {
      folderId?: string | null;
      databaseId?: string | null;
      pinned?: boolean;
      tagLabel?: string;
      title?: string;
    }) => {
      try {
        const folderId =
          opts?.folderId !== undefined
            ? opts.folderId
            : navTarget.kind === 'folder'
              ? navTarget.folderId
              : null;
        const databaseId =
          opts?.databaseId !== undefined
            ? opts.databaseId
            : navTarget.kind === 'database' && workspace.defaultDatabase
              ? SYS_DEFAULT_DATABASE_ID
              : null;
        const created = await api.createNote({
          title: opts?.title ?? '',
          folder_id: databaseId ? null : folderId,
          database_id: databaseId,
          pinned: opts?.pinned ?? false,
          tags: opts?.tagLabel ? [opts.tagLabel] : undefined,
        });
        setActiveWhiteboardId(null);
        setFocusMode(false);
        setActiveNoteId(created.id);
        setPendingScrollHeading(null);
        recordRecentNote(created.id);
        navHistory.push({ kind: 'note', noteId: created.id, navTarget: navTargetRef.current });
        void refreshWorkspace();
      } catch (err) {
        pushToast({
          tone: 'error',
          title: '创建文档失败',
          description: err instanceof Error ? err.message : undefined,
        });
      }
    },
    [api, navTarget, workspace.defaultDatabase, recordRecentNote, navHistory, refreshWorkspace, pushToast],
  );

  const handleInstantiateTemplate = useCallback(
    async (templateId: string, opts: InstantiateTemplateOptions) => {
      try {
        const folderId =
          opts.target === 'database'
            ? null
            : opts.folderId !== undefined
              ? opts.folderId
              : navTarget.kind === 'folder'
                ? navTarget.folderId
                : null;
        const created = await api.instantiateTemplate(templateId, {
          target: opts.target,
          folder_id: folderId,
          title: opts.title,
          extra_tags: opts.extraTags && opts.extraTags.length > 0 ? opts.extraTags : undefined,
          extra_properties:
            opts.extraProperties && Object.keys(opts.extraProperties).length > 0
              ? opts.extraProperties
              : undefined,
        });
        const nextNavTarget: NavTarget =
          opts.target === 'database' ? { kind: 'database' } : navTargetRef.current;
        if (opts.target === 'database') {
          setNavTarget(nextNavTarget);
        }
        setActiveWhiteboardId(null);
        setFocusMode(false);
        setActiveNoteId(created.id);
        setPendingScrollHeading(null);
        recordRecentNote(created.id);
        navHistory.push({ kind: 'note', noteId: created.id, navTarget: nextNavTarget });
        void refreshWorkspace();
      } catch (err) {
        pushToast({
          tone: 'error',
          title: '从模板创建文档失败',
          description: err instanceof Error ? err.message : undefined,
        });
      }
    },
    [api, navTarget, recordRecentNote, navHistory, refreshWorkspace, pushToast],
  );

  // Global keyboard shortcuts: Cmd+N, Cmd+K, Cmd+\, Cmd+., Cmd+/ (Shortcuts), Esc
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      const mod = e.metaKey || e.ctrlKey;
      const key = e.key.toLowerCase();

      if (mod && key === 'k' && !urlFlags.isQuickNote) {
        e.preventDefault();
        setSearchOpen((v) => !v);
      } else if (mod && !e.altKey && (e.key === '/' || e.code === 'Slash') && !urlFlags.isQuickNote) {
        e.preventDefault();
        setShortcutsOpen((v) => !v);
      } else if (mod && key === 'n') {
        e.preventDefault();
        if (urlFlags.isQuickNote) {
          void createBlankQuickNote();
        } else {
          void handleCreateBlankNote();
        }
      } else if (mod && e.key === '\\' && !urlFlags.isQuickNote) {
        e.preventDefault();
        toggleSidebar();
      } else if (mod && e.key === '.') {
        e.preventDefault();
        if (activeNoteId) {
          setFocusMode((v) => !v);
        }
      } else if (
        e.key === 'Escape' &&
        focusMode &&
        !searchOpen &&
        !settingsOpen &&
        !shortcutsOpen
      ) {
        setFocusMode(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    urlFlags.isQuickNote,
    activeNoteId,
    focusMode,
    searchOpen,
    settingsOpen,
    shortcutsOpen,
    toggleSidebar,
    handleCreateBlankNote,
    createBlankQuickNote,
  ]);

  const contextValue = useMemo<MoteContextValue>(
    () => ({
      api,
      meta,
      desktopSettings,
      refreshDesktopSettings,
      updateDesktopSettings,
      isDesktop: urlFlags.isDesktop,
      isQuickNote: urlFlags.isQuickNote,
      refreshWorkspace,
      markLocalNoteWrite,
      isRecentLocalNoteWrite,
      markLocalWhiteboardWrite,
      isRecentLocalWhiteboardWrite,
      lastEvent,
      eventVersion,
      pushToast,
      dismissToast,
    }),
    [
      api,
      meta,
      desktopSettings,
      refreshDesktopSettings,
      updateDesktopSettings,
      urlFlags.isDesktop,
      urlFlags.isQuickNote,
      refreshWorkspace,
      markLocalNoteWrite,
      isRecentLocalNoteWrite,
      markLocalWhiteboardWrite,
      isRecentLocalWhiteboardWrite,
      lastEvent,
      eventVersion,
      pushToast,
      dismissToast,
    ],
  );

  // Quick Note minimal floating window mode (/?quicknote=1): pure white paper, NO sidebar
  if (urlFlags.isQuickNote) {
    return (
      <MoteContext.Provider value={contextValue}>
        <div
          data-testid="quicknote-window"
          className="flex h-dvh w-full overflow-hidden bg-[var(--bg-paper)] text-[var(--text-primary)]"
        >
          <main className="relative flex min-w-0 flex-1 flex-col overflow-hidden bg-[var(--bg-paper)]">
            {activeNoteId ? (
              <NoteCanvas
                noteId={activeNoteId}
                workspace={workspace}
                sidebarCollapsed
                focusMode={focusMode}
                widePage={false}
                quickNoteMode
                scrollToHeading={
                  pendingScrollHeading?.noteId === activeNoteId
                    ? pendingScrollHeading.heading
                    : null
                }
                onConsumeScrollToHeading={handleConsumeScrollToHeading}
                onToggleWidePage={() => {}}
                onToggleFocusMode={() => setFocusMode((v) => !v)}
                onExitFocusMode={() => setFocusMode(false)}
                onExpandSidebar={() => {}}
                onNavigate={handleNavigate}
                onOpenNote={handleOpenNote}
                onBack={() => {}}
                onNewQuickNote={() => void createBlankQuickNote()}
                onQuickNoteDone={() => {
                  pushToast({ tone: 'success', title: '已保存' });
                  if (typeof window !== 'undefined' && typeof window.close === 'function') {
                    window.close();
                  }
                }}
              />
            ) : (
              <div className="flex h-full items-center justify-center text-xs text-[var(--text-muted)]">
                准备空白纸面…
              </div>
            )}
          </main>
          <ToastHost toasts={toasts} onDismiss={dismissToast} />
        </div>
      </MoteContext.Provider>
    );
  }

  const showSidebar = !prefs.sidebarCollapsed && !focusMode;

  const renderMainPane = () => {
    if (activeWhiteboardId) {
      return (
        <WhiteboardWorkspaceView
          whiteboardId={activeWhiteboardId}
          workspace={workspace}
          sidebarCollapsed={prefs.sidebarCollapsed}
          historyControls={historyControls}
          onExpandSidebar={toggleSidebar}
          onNavigate={handleNavigate}
          onOpenNote={(id) => handleOpenNote(id)}
          onBack={() => {
            setActiveWhiteboardId(null);
            setNavTarget({ kind: 'whiteboards' });
            navHistory.push({ kind: 'view', navTarget: { kind: 'whiteboards' } });
          }}
        />
      );
    }

    if (activeNoteId) {
      return (
        <NoteCanvas
          noteId={activeNoteId}
          workspace={workspace}
          sidebarCollapsed={prefs.sidebarCollapsed}
          focusMode={focusMode}
          widePage={prefs.widePage}
          historyControls={historyControls}
          scrollToHeading={
            pendingScrollHeading?.noteId === activeNoteId ? pendingScrollHeading.heading : null
          }
          onConsumeScrollToHeading={handleConsumeScrollToHeading}
          onToggleWidePage={() => updatePrefs({ widePage: !prefs.widePage })}
          onToggleFocusMode={() => setFocusMode((v) => !v)}
          onExitFocusMode={() => setFocusMode(false)}
          onExpandSidebar={toggleSidebar}
          onNavigate={handleNavigate}
          onOpenNote={handleOpenNote}
          onOpenWhiteboard={handleOpenWhiteboard}
          onBack={() => {
            setActiveNoteId(null);
            setPendingScrollHeading(null);
            setFocusMode(false);
            navHistory.push({ kind: 'view', navTarget: navTargetRef.current });
          }}
        />
      );
    }

    switch (navTarget.kind) {
      case 'home':
      case 'pinned':
      case 'folder':
      case 'tag':
        return (
          <DocumentsHomeView
            navTarget={navTarget}
            workspace={workspace}
            viewMode={prefs.homeViewMode}
            onChangeViewMode={(mode) => updatePrefs({ homeViewMode: mode })}
            sidebarCollapsed={prefs.sidebarCollapsed}
            historyControls={historyControls}
            onExpandSidebar={toggleSidebar}
            onNavigate={handleNavigate}
            onOpenNote={handleOpenNote}
            onCreateBlankNote={(opts) => void handleCreateBlankNote(opts)}
            onInstantiateTemplate={(tplId, opts) => void handleInstantiateTemplate(tplId, opts)}
          />
        );
      case 'whiteboards':
        return (
          <WhiteboardsView
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            historyControls={historyControls}
            onExpandSidebar={toggleSidebar}
            onOpenWhiteboard={handleOpenWhiteboard}
            onCreateWhiteboard={(opts) => void handleCreateWhiteboard(opts)}
          />
        );
      case 'database':
        return (
          <DatabaseView
            activeViewId={navTarget.viewId}
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            historyControls={historyControls}
            onExpandSidebar={toggleSidebar}
            onNavigate={handleNavigate}
            onOpenNote={handleOpenNote}
            onInstantiateTemplate={(tplId, opts) => void handleInstantiateTemplate(tplId, opts)}
          />
        );
      case 'templates':
        return (
          <TemplatesView
            activeTemplateId={navTarget.templateId}
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            historyControls={historyControls}
            onExpandSidebar={toggleSidebar}
            onNavigate={handleNavigate}
            onInstantiateTemplate={(tplId, opts) => void handleInstantiateTemplate(tplId, opts)}
          />
        );
      case 'trash':
        return (
          <TrashView
            workspace={workspace}
            sidebarCollapsed={prefs.sidebarCollapsed}
            historyControls={historyControls}
            onExpandSidebar={toggleSidebar}
            onOpenNote={handleOpenNote}
            onOpenWhiteboard={handleOpenWhiteboard}
          />
        );
    }
  };

  return (
    <MoteContext.Provider value={contextValue}>
      <div className="flex h-dvh w-full overflow-hidden bg-[var(--bg-window)] text-[var(--text-primary)]">
        {/* Frameless left sidebar directly on #eff0f1 window surface */}
        {showSidebar && (
          <Sidebar
            workspace={workspace}
            navTarget={navTarget}
            activeNoteId={activeNoteId}
            activeWhiteboardId={activeWhiteboardId}
            width={prefs.sidebarWidth}
            onResizeWidth={(w) => updatePrefs({ sidebarWidth: w })}
            onNavigate={handleNavigate}
            onOpenNote={handleOpenNote}
            onOpenWhiteboard={handleOpenWhiteboard}
            onCollapse={toggleSidebar}
            onOpenSearch={() => setSearchOpen(true)}
            onOpenSettings={handleOpenSettings}
            onOpenShortcuts={() => setShortcutsOpen(true)}
            onCreateBlankNote={(opts) => void handleCreateBlankNote(opts)}
            onCreateWhiteboard={(opts) => void handleCreateWhiteboard(opts)}
          />
        )}

        {/* Right pure white paper flush to top/right/bottom casting only exact shadow_note */}
        <main className="mote-paper relative flex min-w-0 flex-1 flex-col overflow-hidden">
          {renderMainPane()}
        </main>

        {/* Modals & Toasts */}
        <CommandSearchModal
          open={searchOpen}
          workspace={workspace}
          recentNoteIds={recentNoteIds}
          onClose={() => setSearchOpen(false)}
          onSelectNote={handleOpenNote}
          onSelectWhiteboard={handleOpenWhiteboard}
          onCreateWithTitle={(title) => void handleCreateBlankNote({ title })}
          onInstantiateTemplate={(tplId, opts) => void handleInstantiateTemplate(tplId, opts)}
        />

        <SettingsModal
          open={settingsOpen}
          initialTab={settingsTab}
          workspace={workspace}
          prefs={prefs}
          onUpdatePrefs={updatePrefs}
          onClose={() => setSettingsOpen(false)}
          onNavigateDatabase={() => handleNavigate({ kind: 'database' })}
          onOpenShortcuts={() => setShortcutsOpen(true)}
        />

        <ShortcutsModal
          open={shortcutsOpen}
          onClose={() => setShortcutsOpen(false)}
          quickNoteHotkey={desktopSettings.quicknote_hotkey}
        />

        <ToastHost toasts={toasts} onDismiss={dismissToast} />
      </div>
    </MoteContext.Provider>
  );
}

export default App;

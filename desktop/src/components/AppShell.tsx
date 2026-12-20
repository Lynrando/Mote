import React, { lazy, Suspense, useEffect, useRef, useState } from 'react';
import {
  ArrowLeftRight,
  ChevronLeft,
  ChevronRight,
  Maximize2,
  Minimize2,
  PanelLeft,
  Search,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { AppRoute, WorkspaceSnapshot } from '../types/mote';
import { Sidebar } from './Sidebar';
import { ToastHost } from './ToastHost';
import { TopbarProvider, useTopbarTargets } from './TopbarSlot';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';
import { IS_MAC } from '../utils/format';
import { formatShortcutDisplay, matchesShortcutEvent, resolveShortcut } from '../utils/shortcuts';
import {
  loadCollectionView,
  loadCommandPalette,
  loadGraphView,
  loadHiddenSpaceView,
  loadHomeView,
  loadInboxView,
  loadLintModal,
  loadNoteEditor,
  loadSettingsView,
  loadSkillsView,
  loadWhiteboardView,
} from './routePreload';

// Aggressive route- & modal-level lazy loading so initial Home load parses ZERO
// Editor/Canvas/Mermaid/KaTeX/CommandPalette/Onboarding JS!
const HomeView = lazy(loadHomeView);
const InboxView = lazy(loadInboxView);
const SkillsView = lazy(loadSkillsView);
const NoteEditor = lazy(loadNoteEditor);
const CollectionView = lazy(loadCollectionView);
const WhiteboardView = lazy(loadWhiteboardView);
const GraphView = lazy(loadGraphView);
const HiddenSpaceView = lazy(loadHiddenSpaceView);
const SettingsView = lazy(loadSettingsView);
const CommandPalette = lazy(loadCommandPalette);
const ShortcutsModal = lazy(() => import('../views/ShortcutsModal').then((m) => ({ default: m.ShortcutsModal })));
const OnboardingView = lazy(() => import('../views/OnboardingView').then((m) => ({ default: m.OnboardingView })));
const LintModal = lazy(loadLintModal);
const RelayPairModal = lazy(() => import('./RelayPairModal').then((m) => ({ default: m.RelayPairModal })));

function describeRouteLabel(r: AppRoute | null, workspace: WorkspaceSnapshot | null): string | null {
  if (!r) return null;
  switch (r.kind) {
    case 'home': {
      if (r.folderId) {
        return workspace?.folders.find((f) => f.id === r.folderId)?.name || 'Folder';
      }
      if (r.tag) return `#${r.tag}`;
      if (r.filter === 'favorites') return 'Favorites';
      return 'Workspace';
    }
    case 'inbox':
      return 'Inbox';
    case 'skills':
      return 'Skills';
    case 'note':
      return workspace?.notes.find((n) => n.id === r.noteId)?.title || 'Note';
    case 'collection':
      return workspace?.databases.find((d) => d.id === r.collectionId)?.name || 'Collection';
    case 'whiteboard':
      return workspace?.whiteboards.find((w) => w.id === r.whiteboardId)?.title || 'Canvas';
    case 'graph':
      return 'Graph';
    case 'hidden':
      return 'Hidden Space';
    case 'settings':
      return 'Settings';
    default:
      return null;
  }
}

function RouteSurface({
  r,
  scrollTarget = 'primary',
  useGlobalTopbar = false,
  isActivePane = true,
}: {
  r: AppRoute;
  scrollTarget?: string;
  useGlobalTopbar?: boolean;
  isActivePane?: boolean;
}) {
  return (
    <Suspense fallback={null}>
      {r.kind === 'home' && <HomeView folderId={r.folderId} tag={r.tag} filter={r.filter} useGlobalTopbar={useGlobalTopbar} />}
      {r.kind === 'inbox' && <InboxView useGlobalTopbar={useGlobalTopbar} isActivePane={isActivePane} />}
      {r.kind === 'skills' && <SkillsView useGlobalTopbar={useGlobalTopbar} />}
      {r.kind === 'note' && <NoteEditor noteId={r.noteId} heading={r.heading} scrollTarget={scrollTarget} useGlobalTopbar={useGlobalTopbar} />}
      {r.kind === 'collection' && (
        <CollectionView
          key={r.collectionId}
          collectionId={r.collectionId}
          initialRecordId={r.recordId}
          useGlobalTopbar={useGlobalTopbar}
        />
      )}
      {r.kind === 'whiteboard' && (
        <WhiteboardView key={r.whiteboardId} whiteboardId={r.whiteboardId} useGlobalTopbar={useGlobalTopbar} />
      )}
      {r.kind === 'graph' && <GraphView focusId={r.focusId} useGlobalTopbar={useGlobalTopbar} />}
      {r.kind === 'hidden' && <HiddenSpaceView useGlobalTopbar={useGlobalTopbar} />}
      {r.kind === 'settings' && <SettingsView initialTab={r.tab} useGlobalTopbar={useGlobalTopbar} />}
    </Suspense>
  );
}

export function AppShell() {
  return (
    <TopbarProvider>
      <AppShellInner />
    </TopbarProvider>
  );
}

function AppShellInner() {
  const { setLeftEl, setRightEl } = useTopbarTargets();
  const {
    ready,
    workspace,
    prefs,
    route,
    splitRoute,
    activePane,
    setActivePane,
    canGoBack,
    canGoForward,
    previousRoute,
    nextRoute,
    toasts,
    updatePrefs,
    navigate,
    goBack,
    goForward,
    toggleSplit,
    closeSplit,
    swapSplitPanes,
    promoteSplitToPrimary,
    commandPaletteOpen,
    shortcutsOpen,
    lintModalOpen,
    pendingRelayPair,
    clearPendingRelayPair,
    setCommandPaletteOpen,
    setShortcutsOpen,
    dismissToast,
    createAndOpenNote,
  } = useWorkspace();

  const [hoverSidebar, setHoverSidebar] = useState(false);
  const [hoverSidebarMounted, setHoverSidebarMounted] = useState(false);
  const [hoverSidebarVisible, setHoverSidebarVisible] = useState(false);
  const [sidebarBusy, setSidebarBusy] = useState(false);
  const [replayOnboarding, setReplayOnboarding] = useState(false);
  const [focusModeActive, setFocusModeActive] = useState(false);
  const [contentScrolled, setContentScrolled] = useState(false);
  const [splitRatio, setSplitRatio] = useState(50); // 32% - 68%
  const mainContainerRef = useRef<HTMLElement | null>(null);
  const primaryPaneRef = useRef<HTMLDivElement | null>(null);
  const hoverCloseTimerRef = useRef<number | null>(null);
  const suppressHoverUntilLeaveRef = useRef(false);
  const sidebarBusyRef = useRef(false);

  useEffect(() => {
    sidebarBusyRef.current = sidebarBusy;
  }, [sidebarBusy]);

  useEffect(() => {
    if (commandPaletteOpen || shortcutsOpen || lintModalOpen || pendingRelayPair) {
      setHoverSidebar(false);
    }
  }, [commandPaletteOpen, shortcutsOpen, lintModalOpen, pendingRelayPair]);

  // Smooth GPU enter + exit lifecycle for the hover-revealed Floating Sidebar Lens
  useEffect(() => {
    if (hoverSidebar) {
      setHoverSidebarMounted(true);
      const raf = requestAnimationFrame(() => setHoverSidebarVisible(true));
      return () => cancelAnimationFrame(raf);
    }
    setHoverSidebarVisible(false);
    const timer = window.setTimeout(() => setHoverSidebarMounted(false), 360);
    return () => window.clearTimeout(timer);
  }, [hoverSidebar]);

  const openHoverSidebar = () => {
    if (suppressHoverUntilLeaveRef.current) return;
    if (hoverCloseTimerRef.current) {
      window.clearTimeout(hoverCloseTimerRef.current);
      hoverCloseTimerRef.current = null;
    }
    setHoverSidebar(true);
  };

  const scheduleCloseHoverSidebar = () => {
    suppressHoverUntilLeaveRef.current = false;
    if (sidebarBusyRef.current) return;
    if (hoverCloseTimerRef.current) window.clearTimeout(hoverCloseTimerRef.current);
    hoverCloseTimerRef.current = window.setTimeout(() => {
      hoverCloseTimerRef.current = null;
      if (!sidebarBusyRef.current) {
        setHoverSidebar(false);
      }
    }, 220);
  };

  useEffect(() => {
    const onReplay = () => setReplayOnboarding(true);
    const onFocusEvt = (e: Event) => setFocusModeActive(Boolean((e as CustomEvent<boolean>).detail));
    window.addEventListener('mote:replay-onboarding', onReplay);
    window.addEventListener('mote:focus-mode', onFocusEvt);
    return () => {
      window.removeEventListener('mote:replay-onboarding', onReplay);
      window.removeEventListener('mote:focus-mode', onFocusEvt);
    };
  }, []);

  // Track primary scroll container top offset for subtle topbar scroll-edge veil (main/app.go)
  useEffect(() => {
    setContentScrolled(false);
    const onScroll = (e: Event) => {
      const target = e.target as HTMLElement | null;
      if (target && target.getAttribute?.('data-mote-scroll') === 'primary') {
        setContentScrolled(target.scrollTop > 1);
      }
    };
    document.addEventListener('scroll', onScroll, true);
    return () => document.removeEventListener('scroll', onScroll, true);
  }, [route]);

  // Global keyboard shortcuts & Electron native menu commands
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (hoverSidebar) {
          e.preventDefault();
          suppressHoverUntilLeaveRef.current = true;
          setHoverSidebar(false);
          return;
        }
      }
      const sc = prefs.shortcuts;
      if (matchesShortcutEvent(e, resolveShortcut('command_palette', sc))) {
        // Don't hijack Cmd+K when text is actively selected inside editor (Link popover!)
        const sel = window.getSelection();
        const inProse = document.activeElement?.closest('.ProseMirror');
        if (inProse && sel && !sel.isCollapsed && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') return;
        e.preventDefault();
        setCommandPaletteOpen(!commandPaletteOpen);
      } else if (matchesShortcutEvent(e, resolveShortcut('toggle_split', sc))) {
        e.preventDefault();
        toggleSplit();
      } else if (matchesShortcutEvent(e, resolveShortcut('toggle_sidebar', sc))) {
        e.preventDefault();
        void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed });
      } else if (matchesShortcutEvent(e, resolveShortcut('new_note', sc))) {
        e.preventDefault();
        void createAndOpenNote({ folderId: route.kind === 'home' ? route.folderId ?? null : null });
      } else if (matchesShortcutEvent(e, resolveShortcut('hidden_space', sc))) {
        e.preventDefault();
        navigate(route.kind === 'hidden' ? { kind: 'home' } : { kind: 'hidden' });
      } else if (matchesShortcutEvent(e, resolveShortcut('open_settings', sc))) {
        e.preventDefault();
        navigate(route.kind === 'settings' ? { kind: 'home' } : { kind: 'settings' });
      } else if (matchesShortcutEvent(e, resolveShortcut('open_shortcuts', sc))) {
        e.preventDefault();
        setShortcutsOpen(!shortcutsOpen);
      } else if (matchesShortcutEvent(e, resolveShortcut('nav_back', sc))) {
        if (route.kind === 'whiteboard') return;
        e.preventDefault();
        goBack();
      } else if (matchesShortcutEvent(e, resolveShortcut('nav_forward', sc))) {
        if (route.kind === 'whiteboard') return;
        e.preventDefault();
        goForward();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [
    commandPaletteOpen,
    createAndOpenNote,
    goBack,
    goForward,
    hoverSidebar,
    navigate,
    prefs.shortcuts,
    prefs.sidebar_collapsed,
    route,
    setCommandPaletteOpen,
    setShortcutsOpen,
    shortcutsOpen,
    toggleSplit,
    updatePrefs,
  ]);

  const commandPalettePresence = useAnimatedPresence(commandPaletteOpen, 180);
  const shortcutsPresence = useAnimatedPresence(shortcutsOpen, 180);
  const lintModalPresence = useAnimatedPresence(lintModalOpen, 180);
  const relayPairOpen = ready && Boolean(pendingRelayPair);
  const relayPairPresence = useAnimatedPresence(relayPairOpen, 180);

  useEffect(() => {
    return window.moteDesktop?.onWindowCommand((cmd) => {
      switch (cmd) {
        case 'new-note':
          void createAndOpenNote({ folderId: route.kind === 'home' ? route.folderId ?? null : null });
          break;
        case 'command-palette':
          setCommandPaletteOpen(!commandPaletteOpen);
          break;
        case 'toggle-sidebar':
          void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed });
          break;
        case 'toggle-split':
          toggleSplit();
          break;
        case 'toggle-hidden':
          navigate(route.kind === 'hidden' ? { kind: 'home' } : { kind: 'hidden' });
          break;
        case 'open-graph':
          navigate({ kind: 'graph' });
          break;
        case 'open-settings':
          navigate(route.kind === 'settings' ? { kind: 'home' } : { kind: 'settings' });
          break;
        case 'open-shortcuts':
          setShortcutsOpen(!shortcutsOpen);
          break;
        case 'privacy-lock':
          if (route.kind === 'hidden') navigate({ kind: 'home' });
          if (splitRoute?.kind === 'hidden') closeSplit();
          break;
        case 'save':
        case 'find':
        case 'find-replace':
          window.dispatchEvent(new CustomEvent('mote:window-command', { detail: cmd }));
          break;
      }
    });
  }, [
    closeSplit,
    commandPaletteOpen,
    createAndOpenNote,
    navigate,
    prefs.sidebar_collapsed,
    route,
    setCommandPaletteOpen,
    setShortcutsOpen,
    shortcutsOpen,
    splitRoute,
    toggleSplit,
    updatePrefs,
  ]);

  // Native macOS scroll-activity fade: show slim scrollbar ONLY while actively scrolling (zero React re-renders)
  useEffect(() => {
    const timers = new WeakMap<Element, number>();
    const onScroll = (e: Event) => {
      const target = e.target;
      if (!(target instanceof Element)) return;
      target.classList.add('mote-scrolling');
      const prev = timers.get(target);
      if (prev) window.clearTimeout(prev);
      const id = window.setTimeout(() => {
        target.classList.remove('mote-scrolling');
        timers.delete(target);
      }, 720);
      timers.set(target, id);
    };
    document.addEventListener('scroll', onScroll, { capture: true, passive: true });
    return () => {
      document.removeEventListener('scroll', onScroll, { capture: true });
    };
  }, []);

  const startSplitResize = (e: React.MouseEvent) => {
    e.preventDefault();
    const container = mainContainerRef.current;
    const primaryEl = primaryPaneRef.current;
    if (!container) return;
    const rect = container.getBoundingClientRect();
    let finalPct = splitRatio;
    let rafId: number | null = null;
    document.body.classList.add('mote-resizing-col');

    const onMove = (ev: MouseEvent) => {
      const pct = ((ev.clientX - rect.left) / Math.max(1, rect.width)) * 100;
      finalPct = Math.max(32, Math.min(68, Math.round(pct * 10) / 10));
      if (rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        if (primaryEl) {
          primaryEl.style.width = `${finalPct}%`;
        }
      });
    };
    const onUp = () => {
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
        rafId = null;
      }
      document.body.classList.remove('mote-resizing-col');
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      setSplitRatio(finalPct);
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  const routeLabel = (r: AppRoute): string => {
    if (r.kind === 'inbox') return 'Inbox';
    if (r.kind === 'skills') return 'Skills';
    if (r.kind === 'note') return workspace?.notes.find((n) => n.id === r.noteId)?.title || 'Untitled Note';
    if (r.kind === 'collection') return workspace?.databases.find((d) => d.id === r.collectionId)?.name || 'Collection';
    if (r.kind === 'whiteboard') return workspace?.whiteboards.find((w) => w.id === r.whiteboardId)?.title || 'Canvas';
    if (r.kind === 'graph') return 'Graph';
    if (r.kind === 'hidden') return 'Hidden';
    if (r.kind === 'settings') return 'Settings';
    return 'Workspace';
  };

  const dockedSidebar = !prefs.sidebar_collapsed && !focusModeActive;
  const showOnboarding = ready && (!prefs.onboarding_completed || replayOnboarding);
  const showProseVeil = route.kind === 'note' || route.kind === 'collection';
  const showCanvasVeil = route.kind === 'whiteboard';
  const showCenterSearchPill = !dockedSidebar && !focusModeActive && route.kind === 'home' && !splitRoute;

  return (
    <div
      onMouseUp={(e) => {
        if (e.button === 3 && canGoBack) {
          e.preventDefault();
          goBack();
        } else if (e.button === 4 && canGoForward) {
          e.preventDefault();
          goForward();
        }
      }}
      className="mote-app-bg relative flex h-full w-full overflow-hidden"
    >
      {/* Continuous Edge-to-Edge Stage Veils (GPU-composited opacity crossfade so Home ↔ Document transitions never repaint the viewport) */}
      <div
        aria-hidden
        className={`mote-stage-veil-prose pointer-events-none absolute inset-0 z-0 transition-opacity duration-[280ms] ease-[var(--mote-ease-hover)] ${
          showProseVeil ? 'opacity-100' : 'opacity-0'
        }`}
      />
      <div
        aria-hidden
        className={`mote-stage-veil-canvas pointer-events-none absolute inset-0 z-0 transition-opacity duration-[280ms] ease-[var(--mote-ease-hover)] ${
          showCanvasVeil ? 'opacity-100' : 'opacity-0'
        }`}
      />

      {/* Full-Bleed Scroll-Edge Topbar Veil (silky opacity fade, spans x=0..winW underneath docked z-20 sidebar) */}
      {route.kind !== 'whiteboard' && !focusModeActive && (
        <div
          aria-hidden
          className={`mote-topbar-scroll-edge pointer-events-none absolute top-0 right-0 left-0 z-[15] h-[82px] transition-opacity duration-[var(--mote-dur-normal)] ease-[var(--mote-ease-fade)] ${
            contentScrolled ? 'opacity-100' : 'opacity-0'
          }`}
        />
      )}

      {/* Freestanding Floating 24px Rounded Liquid Glass Sidebar Island (inset 10px) */}
      {dockedSidebar && (
        <div className="mote-sidebar-dock-in relative z-20 flex h-full shrink-0 py-[10px] pl-[10px]">
          <Sidebar
            floating={false}
            onCollapse={() => {
              suppressHoverUntilLeaveRef.current = true;
              setHoverSidebar(false);
              setHoverSidebarMounted(false);
            }}
          />
        </div>
      )}

      {/* Hover-revealed Floating Sidebar Lens with full-width hover bridge & smooth GPU enter/exit */}
      {!dockedSidebar && !focusModeActive && hoverSidebarMounted && (
        <>
          {hoverSidebar && (
            <div
              aria-hidden
              onMouseEnter={openHoverSidebar}
              onMouseLeave={scheduleCloseHoverSidebar}
              style={{ width: Math.max(180, (prefs.sidebar_width || 220) + 16) }}
              className="fixed top-[54px] left-[10px] z-30 h-[18px]"
            />
          )}
          <Sidebar
            floating
            open={hoverSidebarVisible}
            onMouseEnter={openHoverSidebar}
            onMouseLeave={scheduleCloseHoverSidebar}
            onInteractionChange={setSidebarBusy}
          />
        </>
      )}

      {/* Full-Bleed Main Content Stage (no isolating z-index/overflow here so topbar z-30 stays above full-bleed z-[15] veil) */}
      <div className="relative flex min-w-0 flex-1 flex-col">
        {/* Floating macOS 26 Tahoe Liquid Glass Capsule Topbar (HeaderH = 54px, Top = 10.75px, 1:1 mygo-0.1.1) */}
        <header
          className={`mote-drag-region mote-no-print pointer-events-none absolute top-[10.75px] right-0 left-0 z-30 flex h-[54px] items-center justify-between gap-2.5 pr-[28px] ${
            !dockedSidebar ? (IS_MAC ? 'pl-[92px]' : 'pl-[30px]') : 'pl-[20px]'
          }`}
        >
          {focusModeActive ? (
            <div className="pointer-events-auto ml-auto flex items-center">
              <button
                type="button"
                onClick={() => window.dispatchEvent(new CustomEvent('mote:exit-focus'))}
                className="mote-glass-pill mote-no-drag inline-flex h-[28px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
              >
                <Minimize2 className="h-[12.5px] w-[12.5px]" />
                <span>Exit focus</span>
              </button>
            </div>
          ) : (
            <>
              {/* Left Floating Capsule Cluster (NO overflow-hidden so glass pill shadows render unclipped!) */}
              <div className="pointer-events-auto flex min-w-0 flex-1 items-center gap-2">
                {!dockedSidebar && (
                  <button
                    type="button"
                    title={`Sidebar${formatShortcutDisplay('toggle_sidebar', prefs.shortcuts) ? ` (${formatShortcutDisplay('toggle_sidebar', prefs.shortcuts)})` : ''}`}
                    onMouseEnter={openHoverSidebar}
                    onMouseLeave={scheduleCloseHoverSidebar}
                    onClick={() => {
                      suppressHoverUntilLeaveRef.current = false;
                      setHoverSidebar(false);
                      void updatePrefs({ sidebar_collapsed: false });
                    }}
                    className={`mote-glass-pill mote-no-drag inline-flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-full transition-colors hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer ${
                      hoverSidebar ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-fg)]'
                    }`}
                  >
                    <PanelLeft className="h-[15px] w-[15px]" />
                  </button>
                )}

                {(canGoBack || canGoForward) && route.kind !== 'settings' && route.kind !== 'hidden' && (() => {
                  const backTarget = describeRouteLabel(previousRoute, workspace);
                  const forwardTarget = describeRouteLabel(nextRoute, workspace);
                  const backShortcut = formatShortcutDisplay('nav_back', prefs.shortcuts);
                  const forwardShortcut = formatShortcutDisplay('nav_forward', prefs.shortcuts);
                  const backTitle = `${backTarget ? `Back to ${backTarget}` : 'Back'}${backShortcut ? ` (${backShortcut})` : ''}`;
                  const forwardTitle = `${forwardTarget ? `Forward to ${forwardTarget}` : 'Forward'}${forwardShortcut ? ` (${forwardShortcut})` : ''}`;
                  return (
                    <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] shrink-0 items-center rounded-full px-[3px] text-[var(--mote-fg)]">
                      <button
                        type="button"
                        disabled={!canGoBack}
                        aria-label="Back"
                        title={backTitle}
                        onClick={() => goBack()}
                        className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] disabled:opacity-30 disabled:pointer-events-none cursor-pointer"
                      >
                        <ChevronLeft className="h-[15px] w-[15px]" />
                      </button>
                      <button
                        type="button"
                        disabled={!canGoForward}
                        aria-label="Forward"
                        title={forwardTitle}
                        onClick={() => goForward()}
                        className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] disabled:opacity-30 disabled:pointer-events-none cursor-pointer"
                      >
                        <ChevronRight className="h-[15px] w-[15px]" />
                      </button>
                    </div>
                  );
                })()}

                {/* Contextual Left Liquid Glass Slot (All|Favorites / Breadcrumb / Canvas Title / Settings Back) */}
                <div ref={setLeftEl} data-mote-topbar-slot="left" className="mote-no-drag flex min-w-0 items-center gap-2" />
              </div>

              {/* Centered Floating Liquid Glass Search Capsule (260px, fades when hover sidebar opens) */}
              {showCenterSearchPill && (
                <button
                  type="button"
                  title={`Search${formatShortcutDisplay('command_palette', prefs.shortcuts) ? ` (${formatShortcutDisplay('command_palette', prefs.shortcuts)})` : ''}`}
                  onMouseEnter={() => void loadCommandPalette()}
                  onFocus={() => void loadCommandPalette()}
                  onClick={() => setCommandPaletteOpen(true)}
                  className={`mote-glass-pill mote-no-drag pointer-events-auto inline-flex h-[34px] w-[260px] min-w-[160px] max-w-[320px] shrink-0 items-center justify-between gap-[7px] rounded-full pr-[12px] pl-[14px] text-[12px] text-[var(--mote-muted)] hover:bg-white/80 hover:text-[var(--mote-fg)] dark:hover:bg-white/15 cursor-pointer ${
                    hoverSidebar ? 'pointer-events-none opacity-0' : 'opacity-100'
                  }`}
                >
                  <span className="inline-flex items-center gap-[7px]">
                    <Search className="h-[13.5px] w-[13.5px]" />
                    <span>Search…</span>
                  </span>
                  <span className="text-[11px] font-medium text-[var(--mote-placeholder)]">
                    {formatShortcutDisplay('command_palette', prefs.shortcuts)}
                  </span>
                </button>
              )}

              {/* Right Floating Capsule Cluster (exact per-route pills; HeaderActionsGap = 4px) */}
              <div
                className={`mote-no-drag pointer-events-auto relative flex items-center justify-end gap-[4px] ${
                  showCenterSearchPill ? 'min-w-0 flex-1' : 'shrink-0'
                }`}
              >
                <div ref={setRightEl} data-mote-topbar-slot="right" className="flex items-center gap-[4px]" />
              </div>
            </>
          )}
        </header>

        {/* Primary & Draggable Split View Body (Full-bleed behind floating capsules) */}
        {!ready ? (
          <div className="relative z-10 flex flex-1 items-center justify-center text-sm text-[var(--mote-muted)]">
            Starting Mote…
          </div>
        ) : (
          <main ref={mainContainerRef} className="relative z-10 flex h-full min-h-0 flex-1 overflow-hidden">
            <div
              ref={primaryPaneRef}
              onMouseDown={() => setActivePane('primary')}
              style={splitRoute ? { width: `${splitRatio}%` } : undefined}
              className={`relative min-w-0 overflow-hidden ${splitRoute ? 'flex shrink-0 flex-col pt-[65px]' : 'flex-1'}`}
            >
              {splitRoute && (
                <div className="mote-no-print mx-3 mt-1 mb-1 flex h-[34px] shrink-0 items-center justify-between gap-2 px-0.5 text-[12px]">
                  <div
                    className={`mote-glass-pill inline-flex h-[30px] min-w-0 items-center gap-2 rounded-full px-3 transition-[border-color] ${
                      activePane === 'primary' ? '!border-[var(--mote-accent)]/40' : ''
                    }`}
                  >
                    <span
                      aria-hidden
                      className={`h-[6px] w-[6px] shrink-0 rounded-full transition-colors ${
                        activePane === 'primary' ? 'bg-[var(--mote-accent)]' : 'bg-[var(--mote-muted)]/40'
                      }`}
                    />
                    <span className="truncate font-semibold text-[var(--mote-fg)]">
                      {routeLabel(route)}
                    </span>
                  </div>
                </div>
              )}
              <div className={splitRoute ? 'min-h-0 flex-1 overflow-hidden' : 'h-full w-full overflow-hidden'}>
                <RouteSurface r={route} scrollTarget="primary" useGlobalTopbar={!splitRoute} isActivePane={!splitRoute || activePane === 'primary'} />
              </div>
            </div>

            {splitRoute && (
              <>
                {/* Draggable Split Divider (32%–68%, transparent 8px hit-strip + refined optical glass hairline) */}
                <div
                  onMouseDown={startSplitResize}
                  title="Drag to resize split view"
                  className="mote-no-print group mt-[68px] mb-3 flex w-[8px] shrink-0 cursor-col-resize items-center justify-center"
                >
                  <div className="h-full w-[1px] rounded-full bg-[var(--mote-border)]/85 transition-[width,background-color] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-snappy)] group-hover:w-[3px] group-hover:bg-[var(--mote-accent)]/65" />
                </div>

                <div
                  onMouseDown={() => setActivePane('secondary')}
                  className="mote-fade-in relative mt-[65px] flex min-w-0 flex-1 flex-col overflow-hidden"
                >
                  {/* Floating Liquid Glass Secondary Pane Header Capsules */}
                  <div className="mote-no-print mx-3 mt-1 mb-1 flex h-[34px] shrink-0 items-center justify-between gap-2 px-0.5 text-[12px]">
                    <div
                      className={`mote-glass-pill inline-flex h-[30px] min-w-0 items-center gap-2 rounded-full px-3 transition-[border-color] ${
                        activePane === 'secondary' ? '!border-[var(--mote-accent)]/40' : ''
                      }`}
                    >
                      <span
                        aria-hidden
                        className={`h-[6px] w-[6px] shrink-0 rounded-full transition-colors ${
                          activePane === 'secondary' ? 'bg-[var(--mote-accent)]' : 'bg-[var(--mote-muted)]/40'
                        }`}
                      />
                      <span className="truncate font-semibold text-[var(--mote-fg)]">
                        {routeLabel(splitRoute)}
                      </span>
                    </div>
                    <div className="mote-glass-pill flex h-[30px] shrink-0 items-center gap-0.5 rounded-full px-1 text-[var(--mote-muted)]">
                      <button
                        type="button"
                        title="Swap left and right panes"
                        onClick={swapSplitPanes}
                        className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                      >
                        <ArrowLeftRight className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        title="Promote to full view"
                        onClick={promoteSplitToPrimary}
                        className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                      >
                        <Maximize2 className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        title="Close split view"
                        onClick={closeSplit}
                        className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full hover:bg-red-500/12 hover:text-red-500 cursor-pointer"
                      >
                        <X className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                  <div className="min-h-0 flex-1 overflow-hidden">
                    <RouteSurface r={splitRoute} scrollTarget="secondary" isActivePane={activePane === 'secondary'} />
                  </div>
                </div>
              </>
            )}
          </main>
        )}
      </div>

      {showOnboarding && (
        <Suspense fallback={null}>
          <OnboardingView onComplete={() => setReplayOnboarding(false)} />
        </Suspense>
      )}
      {commandPalettePresence.mounted && (
        <Suspense fallback={null}>
          <CommandPalette />
        </Suspense>
      )}
      {shortcutsPresence.mounted && (
        <Suspense fallback={null}>
          <ShortcutsModal />
        </Suspense>
      )}
      {lintModalPresence.mounted && (
        <Suspense fallback={null}>
          <LintModal />
        </Suspense>
      )}
      {relayPairPresence.mounted && (
        <Suspense fallback={null}>
          <RelayPairModal pair={relayPairOpen ? pendingRelayPair : null} onClose={clearPendingRelayPair} />
        </Suspense>
      )}
      <ToastHost toasts={toasts} onDismiss={dismissToast} />
    </div>
  );
}

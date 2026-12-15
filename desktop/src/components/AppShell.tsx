import React, { lazy, Suspense, useEffect, useRef, useState } from 'react';
import {
  ArrowLeftRight,
  Maximize2,
  PanelLeft,
  Plus,
  Search,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { AppRoute } from '../types/mote';
import { Sidebar } from './Sidebar';
import { ToastHost } from './ToastHost';
import { TopbarProvider, useTopbarTargets } from './TopbarSlot';
import { QuickCreateMenu } from './QuickCreateMenu';
import { IS_MAC, modKey } from '../utils/format';

// Aggressive route- & modal-level lazy loading so initial Home load parses ZERO
// Editor/Canvas/Mermaid/KaTeX/CommandPalette/Onboarding JS!
const HomeView = lazy(() => import('../views/HomeView'));
const InboxView = lazy(() => import('../views/InboxView'));
const SkillsView = lazy(() => import('../views/SkillsView'));
const NoteEditor = lazy(() => import('../editor/NoteEditor'));
const CollectionView = lazy(() => import('../views/CollectionView'));
const WhiteboardView = lazy(() => import('../views/WhiteboardView'));
const GraphView = lazy(() => import('../views/GraphView'));
const HiddenSpaceView = lazy(() => import('../views/HiddenSpaceView'));
const SettingsView = lazy(() => import('../views/SettingsView'));
const CommandPalette = lazy(() => import('../views/CommandPalette').then((m) => ({ default: m.CommandPalette })));
const ShortcutsModal = lazy(() => import('../views/ShortcutsModal').then((m) => ({ default: m.ShortcutsModal })));
const OnboardingView = lazy(() => import('../views/OnboardingView').then((m) => ({ default: m.OnboardingView })));
const LintModal = lazy(() => import('./LintModal').then((m) => ({ default: m.LintModal })));

function RouteSurface({
  r,
  scrollTarget = 'primary',
  useGlobalTopbar = false,
}: {
  r: AppRoute;
  scrollTarget?: string;
  useGlobalTopbar?: boolean;
}) {
  return (
    <Suspense fallback={<div className="flex h-full items-center justify-center text-xs text-[var(--mote-muted)]">Loading…</div>}>
      {r.kind === 'home' && <HomeView folderId={r.folderId} tag={r.tag} filter={r.filter} useGlobalTopbar={useGlobalTopbar} />}
      {r.kind === 'inbox' && <InboxView useGlobalTopbar={useGlobalTopbar} />}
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
    setCommandPaletteOpen,
    setShortcutsOpen,
    dismissToast,
    createAndOpenNote,
  } = useWorkspace();

  const [hoverSidebar, setHoverSidebar] = useState(false);
  const [createMenuOpen, setCreateMenuOpen] = useState(false);
  const [replayOnboarding, setReplayOnboarding] = useState(false);
  const [focusModeActive, setFocusModeActive] = useState(false);
  const [contentScrolled, setContentScrolled] = useState(false);
  const [splitRatio, setSplitRatio] = useState(50); // 32% - 68%
  const [activePane, setActivePane] = useState<'primary' | 'secondary'>('primary');
  const mainContainerRef = useRef<HTMLElement | null>(null);
  const hoverCloseTimerRef = useRef<number | null>(null);
  const createMenuRef = useRef<HTMLDivElement | null>(null);

  const openHoverSidebar = () => {
    if (hoverCloseTimerRef.current) {
      window.clearTimeout(hoverCloseTimerRef.current);
      hoverCloseTimerRef.current = null;
    }
    setHoverSidebar(true);
  };

  const scheduleCloseHoverSidebar = () => {
    if (hoverCloseTimerRef.current) window.clearTimeout(hoverCloseTimerRef.current);
    hoverCloseTimerRef.current = window.setTimeout(() => {
      hoverCloseTimerRef.current = null;
      setHoverSidebar(false);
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
        setContentScrolled(target.scrollTop > 12);
      }
    };
    document.addEventListener('scroll', onScroll, true);
    return () => document.removeEventListener('scroll', onScroll, true);
  }, [route]);

  useEffect(() => {
    if (!createMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (createMenuRef.current && !createMenuRef.current.contains(e.target as Node)) {
        setCreateMenuOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [createMenuOpen]);

  // Global keyboard shortcuts & Electron native menu commands
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (createMenuOpen) {
          e.preventDefault();
          setCreateMenuOpen(false);
          return;
        }
        if (hoverSidebar) {
          e.preventDefault();
          setHoverSidebar(false);
          return;
        }
      }
      const mod = e.metaKey || e.ctrlKey;
      if (!mod) return;
      const k = e.key.toLowerCase();
      if (k === 'k') {
        // Don't hijack Cmd+K when text is actively selected inside editor (Link popover!)
        const sel = window.getSelection();
        const inProse = document.activeElement?.closest('.ProseMirror');
        if (inProse && sel && !sel.isCollapsed) return;
        e.preventDefault();
        setCommandPaletteOpen(!commandPaletteOpen);
      } else if (k === '\\' && e.altKey) {
        e.preventDefault();
        toggleSplit();
      } else if (k === '\\') {
        e.preventDefault();
        void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed });
      } else if (k === 'n' && !e.shiftKey) {
        e.preventDefault();
        void createAndOpenNote({ folderId: route.kind === 'home' ? route.folderId ?? null : null });
      } else if (k === 'h' && e.shiftKey) {
        e.preventDefault();
        navigate(route.kind === 'hidden' ? { kind: 'home' } : { kind: 'hidden' });
      } else if (k === ',') {
        e.preventDefault();
        navigate(route.kind === 'settings' ? { kind: 'home' } : { kind: 'settings' });
      } else if (k === '/') {
        e.preventDefault();
        setShortcutsOpen(!shortcutsOpen);
      } else if (k === '[') {
        if (route.kind === 'whiteboard') return;
        e.preventDefault();
        goBack();
      } else if (k === ']') {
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
    createMenuOpen,
    goBack,
    goForward,
    hoverSidebar,
    navigate,
    prefs.sidebar_collapsed,
    route,
    setCommandPaletteOpen,
    setShortcutsOpen,
    shortcutsOpen,
    toggleSplit,
    updatePrefs,
  ]);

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

  const startSplitResize = (e: React.MouseEvent) => {
    e.preventDefault();
    const container = mainContainerRef.current;
    if (!container) return;
    const rect = container.getBoundingClientRect();
    const onMove = (ev: MouseEvent) => {
      const pct = ((ev.clientX - rect.left) / Math.max(1, rect.width)) * 100;
      setSplitRatio(Math.max(32, Math.min(68, Math.round(pct * 10) / 10)));
    };
    const onUp = () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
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
  const stageVeilClass =
    route.kind === 'note' || route.kind === 'collection'
      ? 'mote-stage-veil-prose'
      : route.kind === 'whiteboard'
        ? 'mote-stage-veil-canvas'
        : 'bg-transparent';
  const showCenterSearchPill = !dockedSidebar && !focusModeActive && route.kind === 'home' && !splitRoute;
  const showHomeCollapsedPlus = !dockedSidebar && !focusModeActive && route.kind === 'home' && !splitRoute;

  return (
    <div className="mote-app-bg relative flex h-full w-full overflow-hidden">
      {/* Continuous Edge-to-Edge Stage Veil underneath floating 24px sidebar island & pills */}
      <div aria-hidden className={`pointer-events-none absolute inset-0 z-0 transition-colors duration-200 ${stageVeilClass}`} />

      {/* Freestanding Floating 24px Rounded Liquid Glass Sidebar Island (inset 10px) */}
      {dockedSidebar && (
        <div className="relative z-20 flex h-full shrink-0 py-[10px] pl-[10px]">
          <Sidebar floating={false} />
        </div>
      )}

      {/* Hover-revealed Floating Sidebar Lens with vertical hover bridge & 220ms calm close delay (1:1 main) */}
      {!dockedSidebar && !focusModeActive && hoverSidebar && (
        <>
          <div
            aria-hidden
            onMouseEnter={openHoverSidebar}
            onMouseLeave={scheduleCloseHoverSidebar}
            className="fixed top-[44px] left-[14px] z-30 h-[28px] w-[140px]"
          />
          <Sidebar
            floating
            onMouseEnter={openHoverSidebar}
            onMouseLeave={scheduleCloseHoverSidebar}
          />
        </>
      )}

      {/* Full-Bleed Main Content Stage (Scrollable views glide cleanly beneath floating glass pills) */}
      <div className="relative z-10 flex min-w-0 flex-1 flex-col overflow-hidden">
        {/* Subtle Scroll-Edge Topbar Veil (only when non-whiteboard route is scrolled) */}
        {contentScrolled && route.kind !== 'whiteboard' && !focusModeActive && (
          <div aria-hidden className="mote-topbar-scroll-edge pointer-events-none absolute top-0 right-0 left-0 z-20 h-[82px]" />
        )}

        {/* Floating macOS 26 Tahoe Liquid Glass Capsule Topbar (HeaderH = 54px, Top = 10.75px, 1:1 main) */}
        <header
          className={`mote-drag-region mote-no-print pointer-events-none absolute top-[10px] right-0 left-0 z-30 flex h-[54px] items-center justify-between gap-2.5 pr-[28px] transition-[padding] duration-200 ${
            !dockedSidebar ? (IS_MAC ? 'pl-[92px]' : 'pl-[30px]') : 'pl-[20px]'
          }`}
        >
          {focusModeActive ? (
            <div className="pointer-events-auto ml-auto flex items-center">
              <button
                type="button"
                onClick={() => window.dispatchEvent(new CustomEvent('mote:exit-focus'))}
                className="mote-glass-pill mote-no-drag inline-flex h-[32px] items-center rounded-full px-3.5 text-[12px] font-medium text-[var(--mote-fg)] hover:opacity-90 cursor-pointer"
              >
                Exit focus
              </button>
            </div>
          ) : (
            <>
              {/* Left Floating Capsule Cluster */}
              <div className="pointer-events-auto flex min-w-0 flex-1 items-center gap-2">
                {!dockedSidebar && (
                  <button
                    type="button"
                    title={`Sidebar (${modKey('CmdOrCtrl+\\')})`}
                    onMouseEnter={openHoverSidebar}
                    onMouseLeave={scheduleCloseHoverSidebar}
                    onClick={() => {
                      setHoverSidebar(false);
                      void updatePrefs({ sidebar_collapsed: false });
                    }}
                    className={`mote-glass-pill mote-no-drag inline-flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-full hover:opacity-90 cursor-pointer ${
                      hoverSidebar ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-fg)]'
                    }`}
                  >
                    <PanelLeft className="h-[15px] w-[15px]" />
                  </button>
                )}

                {/* Contextual Left Liquid Glass Slot (All|Favorites / Breadcrumb / Canvas Title / Settings Back) */}
                <div ref={setLeftEl} className="mote-no-drag flex min-w-0 items-center gap-2 overflow-hidden" />
              </div>

              {/* Centered Floating Liquid Glass Search Capsule (260px, fades when hover sidebar opens) */}
              {showCenterSearchPill && (
                <button
                  type="button"
                  title={`Search (${modKey('CmdOrCtrl+K')})`}
                  onClick={() => setCommandPaletteOpen(true)}
                  className={`mote-glass-pill mote-no-drag pointer-events-auto inline-flex h-[34px] w-[260px] min-w-[160px] max-w-[320px] shrink-0 items-center justify-between gap-[7px] rounded-full pr-[12px] pl-[14px] text-[12.5px] text-[var(--mote-muted)] transition-opacity duration-150 hover:text-[var(--mote-fg)] cursor-pointer ${
                    hoverSidebar ? 'pointer-events-none opacity-0' : 'opacity-100'
                  }`}
                >
                  <span className="inline-flex items-center gap-[7px]">
                    <Search className="h-[13.5px] w-[13.5px]" />
                    <span>Search…</span>
                  </span>
                  <span className="text-[11px] font-medium opacity-70">{modKey('CmdOrCtrl+K')}</span>
                </button>
              )}

              {/* Right Floating Capsule Cluster (exact per-route pills; NO extra utility/blue + clutter) */}
              <div
                className={`mote-no-drag pointer-events-auto relative flex items-center justify-end gap-2 ${
                  showCenterSearchPill ? 'min-w-0 flex-1' : 'shrink-0'
                }`}
              >
                <div ref={setRightEl} className="flex items-center gap-2" />

                {/* Neutral 34x34 Glass Pill "+" ONLY on Home/Browse when sidebar is collapsed (1:1 main) */}
                {showHomeCollapsedPlus && (
                  <div
                    ref={createMenuRef}
                    className={`relative transition-opacity duration-150 ${
                      hoverSidebar ? 'pointer-events-none opacity-0' : 'opacity-100'
                    }`}
                  >
                    <button
                      type="button"
                      title="Create"
                      aria-label="Create new item"
                      onClick={() => setCreateMenuOpen((v) => !v)}
                      className="mote-glass-pill inline-flex h-[34px] w-[34px] items-center justify-center rounded-full text-[var(--mote-fg)] hover:opacity-90 cursor-pointer"
                    >
                      <Plus className="h-[16px] w-[16px]" />
                    </button>
                    {createMenuOpen && <QuickCreateMenu onClose={() => setCreateMenuOpen(false)} />}
                  </div>
                )}
              </div>
            </>
          )}
        </header>

        {/* Primary & Draggable Split View Body (Full-bleed behind floating capsules) */}
        {!ready ? (
          <div className="flex flex-1 items-center justify-center text-sm text-[var(--mote-muted)]">
            Starting Mote…
          </div>
        ) : (
          <main ref={mainContainerRef} className="flex h-full min-h-0 flex-1 overflow-hidden">
            <div
              onMouseDown={() => setActivePane('primary')}
              style={splitRoute ? { width: `${splitRatio}%` } : undefined}
              className={`min-w-0 overflow-hidden ${splitRoute ? 'shrink-0 pt-[65px]' : 'flex-1'} ${
                splitRoute && activePane === 'primary' ? 'ring-1 ring-inset ring-[var(--mote-accent)]/25' : ''
              }`}
            >
              <RouteSurface r={route} scrollTarget="primary" useGlobalTopbar={!splitRoute} />
            </div>

            {splitRoute && (
              <>
                {/* Draggable Split Divider (32%–68%) */}
                <div
                  onMouseDown={startSplitResize}
                  title="Drag to resize split view"
                  className="mote-no-print group mt-[65px] flex w-1.5 shrink-0 cursor-col-resize items-center justify-center bg-[var(--mote-border)] hover:bg-[var(--mote-accent)]/70 transition-colors"
                />

                <div
                  onMouseDown={() => setActivePane('secondary')}
                  className={`relative mt-[65px] flex min-w-0 flex-1 flex-col overflow-hidden ${
                    activePane === 'secondary' ? 'ring-1 ring-inset ring-[var(--mote-accent)]/25' : ''
                  }`}
                >
                  {/* Secondary Pane Header */}
                  <div className="mote-chrome mote-no-print flex h-8 shrink-0 items-center justify-between border-b border-[var(--mote-border)] px-3 text-[11px] text-[var(--mote-muted)]">
                    <span className="truncate font-medium text-[var(--mote-fg)]">{routeLabel(splitRoute)}</span>
                    <div className="flex shrink-0 items-center gap-0.5">
                      <button
                        type="button"
                        title="Swap left and right panes"
                        onClick={swapSplitPanes}
                        className="rounded p-1 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
                      >
                        <ArrowLeftRight className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        title="Promote to full view"
                        onClick={promoteSplitToPrimary}
                        className="rounded p-1 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
                      >
                        <Maximize2 className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        title="Close split view"
                        onClick={closeSplit}
                        className="rounded p-1 hover:bg-red-500/12 hover:text-red-500 cursor-pointer"
                      >
                        <X className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                  <div className="min-h-0 flex-1 overflow-hidden">
                    <RouteSurface r={splitRoute} scrollTarget="secondary" />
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
      {commandPaletteOpen && (
        <Suspense fallback={null}>
          <CommandPalette />
        </Suspense>
      )}
      {shortcutsOpen && (
        <Suspense fallback={null}>
          <ShortcutsModal />
        </Suspense>
      )}
      {lintModalOpen && (
        <Suspense fallback={null}>
          <LintModal />
        </Suspense>
      )}
      <ToastHost toasts={toasts} onDismiss={dismissToast} />
    </div>
  );
}

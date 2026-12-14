import React, { lazy, Suspense, useEffect, useState } from 'react';
import {
  ChevronLeft,
  ChevronRight,
  Columns2,
  FilePlus,
  Layers,
  PanelLeft,
  Plus,
  Search,
  Settings,
  Shapes,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { AppRoute } from '../types/mote';
import { Sidebar } from './Sidebar';
import { ToastHost } from './ToastHost';
import { CommandPalette } from '../views/CommandPalette';
import { ShortcutsModal } from '../views/ShortcutsModal';
import { IS_MAC, modKey } from '../utils/format';

// Aggressive route-level lazy loading so initial Home load parses ZERO Editor/Canvas/Mermaid/KaTeX JS!
const HomeView = lazy(() => import('../views/HomeView'));
const NoteEditor = lazy(() => import('../editor/NoteEditor'));
const CollectionView = lazy(() => import('../views/CollectionView'));
const WhiteboardView = lazy(() => import('../views/WhiteboardView'));
const GraphView = lazy(() => import('../views/GraphView'));
const HiddenSpaceView = lazy(() => import('../views/HiddenSpaceView'));
const SettingsView = lazy(() => import('../views/SettingsView'));

function RouteSurface({ r, scrollTarget = 'primary' }: { r: AppRoute; scrollTarget?: string }) {
  return (
    <Suspense fallback={<div className="flex h-full items-center justify-center text-xs text-[var(--mote-muted)]">Loading…</div>}>
      {r.kind === 'home' && <HomeView folderId={r.folderId} tag={r.tag} filter={r.filter} />}
      {r.kind === 'note' && <NoteEditor noteId={r.noteId} heading={r.heading} scrollTarget={scrollTarget} />}
      {r.kind === 'collection' && <CollectionView key={r.collectionId} collectionId={r.collectionId} initialRecordId={r.recordId} />}
      {r.kind === 'whiteboard' && <WhiteboardView key={r.whiteboardId} whiteboardId={r.whiteboardId} />}
      {r.kind === 'graph' && <GraphView />}
      {r.kind === 'hidden' && <HiddenSpaceView />}
      {r.kind === 'settings' && <SettingsView initialTab={r.tab} />}
    </Suspense>
  );
}

export function AppShell() {
  const {
    ready,
    prefs,
    route,
    splitRoute,
    canGoBack,
    canGoForward,
    toasts,
    updatePrefs,
    navigate,
    goBack,
    goForward,
    toggleSplit,
    closeSplit,
    commandPaletteOpen,
    shortcutsOpen,
    setCommandPaletteOpen,
    setShortcutsOpen,
    dismissToast,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
  } = useWorkspace();

  const [hoverSidebar, setHoverSidebar] = useState(false);
  const [createMenuOpen, setCreateMenuOpen] = useState(false);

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
        e.preventDefault();
        goBack();
      } else if (k === ']') {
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
        case 'save':
        case 'find':
        case 'find-replace':
          window.dispatchEvent(new CustomEvent('mote:window-command', { detail: cmd }));
          break;
      }
    });
  }, [
    commandPaletteOpen,
    createAndOpenNote,
    navigate,
    prefs.sidebar_collapsed,
    route,
    setCommandPaletteOpen,
    setShortcutsOpen,
    shortcutsOpen,
    toggleSplit,
    updatePrefs,
  ]);

  const dockedSidebar = !prefs.sidebar_collapsed;

  return (
    <div className="mote-app-bg flex h-full w-full overflow-hidden">
      {/* Docked Sidebar */}
      {dockedSidebar && <Sidebar floating={false} />}

      {/* Hover-revealed Floating Sidebar (click-outside + zero dead-gap dismiss) */}
      {!dockedSidebar && hoverSidebar && (
        <>
          <div className="fixed inset-0 z-30" onClick={() => setHoverSidebar(false)} />
          <Sidebar floating onMouseLeave={() => setHoverSidebar(false)} />
        </>
      )}

      {/* Main Content Stage */}
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        {/* Streamlined Single-Row Glass Topbar */}
        <header
          className={`mote-drag-region mote-no-print flex h-12 shrink-0 items-center justify-between border-b border-[var(--mote-border)] px-3 ${
            IS_MAC && !dockedSidebar ? 'pl-20' : ''
          }`}
        >
          <div className="mote-no-drag flex items-center gap-1">
            {!dockedSidebar && (
              <button
                type="button"
                title={`Sidebar (${modKey('CmdOrCtrl+\\')})`}
                onMouseEnter={() => setHoverSidebar(true)}
                onClick={() => {
                  setHoverSidebar(false);
                  void updatePrefs({ sidebar_collapsed: false });
                }}
                className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <PanelLeft className="h-4 w-4" />
              </button>
            )}
            <button
              type="button"
              disabled={!canGoBack}
              onClick={goBack}
              title="Back"
              className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-zinc-500/10 disabled:opacity-30 cursor-pointer"
            >
              <ChevronLeft className="h-4 w-4" />
            </button>
            <button
              type="button"
              disabled={!canGoForward}
              onClick={goForward}
              title="Forward"
              className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-zinc-500/10 disabled:opacity-30 cursor-pointer"
            >
              <ChevronRight className="h-4 w-4" />
            </button>
          </div>

          <div className="mote-no-drag relative flex items-center gap-1">
            {!dockedSidebar && (
              <button
                type="button"
                title={`Search (${modKey('CmdOrCtrl+K')})`}
                onClick={() => setCommandPaletteOpen(true)}
                className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1 text-xs text-[var(--mote-muted)] hover:border-[var(--mote-border-strong)] cursor-pointer"
              >
                <Search className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">Search</span>
                <kbd className="font-mono text-[10px] opacity-75">{modKey('CmdOrCtrl+K')}</kbd>
              </button>
            )}

            <div className="relative">
              <button
                type="button"
                title="Create"
                onClick={() => setCreateMenuOpen((v) => !v)}
                className="inline-flex h-7 w-7 items-center justify-center rounded-lg bg-[var(--mote-accent)] text-white hover:opacity-90 cursor-pointer"
              >
                <Plus className="h-4 w-4" />
              </button>
              {createMenuOpen && (
                <div
                  onMouseLeave={() => setCreateMenuOpen(false)}
                  className="mote-glass absolute right-0 top-full z-50 mt-1.5 w-44 rounded-xl p-1 text-xs shadow-xl"
                >
                  <button
                    type="button"
                    onClick={() => {
                      setCreateMenuOpen(false);
                      void createAndOpenNote();
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                  >
                    <FilePlus className="h-3.5 w-3.5 text-[var(--mote-accent)]" /> New Note
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setCreateMenuOpen(false);
                      void createAndOpenCollection();
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                  >
                    <Layers className="h-3.5 w-3.5 text-indigo-500" /> New Collection
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setCreateMenuOpen(false);
                      void createAndOpenWhiteboard();
                    }}
                    className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                  >
                    <Shapes className="h-3.5 w-3.5 text-emerald-500" /> New Canvas
                  </button>
                </div>
              )}
            </div>

            <button
              type="button"
              title={`Toggle Split View (${modKey('CmdOrCtrl+Alt+\\')})`}
              onClick={toggleSplit}
              className={`rounded-lg p-1.5 hover:bg-zinc-500/10 cursor-pointer ${
                splitRoute ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'
              }`}
            >
              <Columns2 className="h-4 w-4" />
            </button>

            {!dockedSidebar && (
              <button
                type="button"
                title={`Settings (${modKey('CmdOrCtrl+,')})`}
                onClick={() => navigate({ kind: 'settings' })}
                className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Settings className="h-4 w-4" />
              </button>
            )}
          </div>
        </header>

        {/* Primary & Optional Split View Body */}
        {!ready ? (
          <div className="flex flex-1 items-center justify-center text-sm text-[var(--mote-muted)]">
            Starting Mote…
          </div>
        ) : (
          <main className="flex min-h-0 flex-1 overflow-hidden">
            <div className="min-w-0 flex-1 overflow-hidden">
              <RouteSurface r={route} scrollTarget="primary" />
            </div>

            {splitRoute && (
              <div className="relative flex min-w-0 flex-1 flex-col overflow-hidden border-l border-[var(--mote-border)]">
                <button
                  type="button"
                  title="Close split view"
                  onClick={closeSplit}
                  className="mote-glass absolute top-2 right-3 z-20 rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
                <RouteSurface r={splitRoute} scrollTarget="secondary" />
              </div>
            )}
          </main>
        )}
      </div>

      <CommandPalette />
      <ShortcutsModal />
      <ToastHost toasts={toasts} onDismiss={dismissToast} />
    </div>
  );
}

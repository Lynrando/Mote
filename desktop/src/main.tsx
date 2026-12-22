import React, { lazy, Suspense, useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { ExternalLink, Pin, PinOff } from 'lucide-react';
import './styles/mote.css';
import { readResumedRoute, WorkspaceProvider, useWorkspace } from './state/useWorkspace';
import { AppShell } from './components/AppShell';
import { preloadRouteChunk } from './components/routePreload';
import { ToastHost } from './components/ToastHost';
import type { AppRoute } from './types/mote';
import { IS_MAC } from './utils/format';

const QuickNoteView = lazy(() => import('./views/ExternalQuickNote'));
const ExternalMDView = lazy(() => import('./views/ExternalMDView'));
const NoteEditor = lazy(() => import('./editor/NoteEditor'));

function PinnedNoteShell({ noteId }: { noteId: string }) {
  const { toasts, dismissToast } = useWorkspace();
  const [alwaysOnTop, setAlwaysOnTop] = useState(true);
  const [status, setStatus] = useState<{ title: string; savingState: 'saved' | 'saving' | 'error' }>({
    title: '',
    savingState: 'saved',
  });

  useEffect(() => {
    void window.moteDesktop?.setWindowTitle(status.title || 'Pinned Note');
  }, [status.title]);

  return (
    <div className="mote-app-bg flex h-full flex-col">
      <header
        className={`mote-chrome mote-drag-region flex h-10 shrink-0 items-center justify-between border-b border-[var(--mote-border)] pr-2.5 text-xs ${
          IS_MAC ? 'pl-20' : 'pl-3'
        }`}
      >
        <div className="flex min-w-0 items-center gap-2 text-[var(--mote-muted)]">
          <span className="truncate font-medium text-[var(--mote-fg)]">{status.title || 'Untitled'}</span>
          <span className="shrink-0 text-[11px]">
            {status.savingState === 'saving' ? 'Saving…' : status.savingState === 'error' ? 'Save error' : 'Saved'}
          </span>
        </div>
        <div className="mote-no-drag flex shrink-0 items-center gap-1">
          <button
            type="button"
            title={alwaysOnTop ? 'Disable always on top' : 'Keep always on top'}
            onClick={async () => {
              const next = await window.moteDesktop?.setAlwaysOnTop(!alwaysOnTop);
              if (typeof next === 'boolean') setAlwaysOnTop(next);
            }}
            className={`rounded-md p-1 cursor-pointer ${
              alwaysOnTop ? 'text-[var(--mote-accent)] bg-[var(--mote-accent-soft)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            {alwaysOnTop ? <Pin className="h-3.5 w-3.5" /> : <PinOff className="h-3.5 w-3.5" />}
          </button>
          <button
            type="button"
            title="Open in main window"
            onClick={() => void window.moteDesktop?.openNoteInMain(noteId)}
            className="rounded-md p-1 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ExternalLink className="h-3.5 w-3.5" />
          </button>
        </div>
      </header>
      <div className="mote-stage-veil-prose min-h-0 flex-1 overflow-hidden">
        <Suspense fallback={<div className="p-6 text-xs text-[var(--mote-muted)]">Loading…</div>}>
          <NoteEditor noteId={noteId} compact respectPageWidth onStatusChange={setStatus} />
        </Suspense>
      </div>
      <ToastHost toasts={toasts} onDismiss={dismissToast} />
    </div>
  );
}

function RootRouter() {
  const hash = window.location.hash || '#/';
  const [initialMainRoute] = useState<AppRoute | undefined>(() => {
    if (!hash.includes('resume=1')) return undefined;
    const resumed = readResumedRoute();
    try {
      window.history.replaceState(null, '', '#/');
    } catch {
      // ignore
    }
    if (resumed) preloadRouteChunk(resumed.kind);
    return resumed;
  });

  // Ultra-lightweight Quick Note window (zero Tiptap/Mermaid/Whiteboard loaded!)
  if (hash.startsWith('#/quicknote')) {
    return (
      <Suspense fallback={null}>
        <QuickNoteView />
      </Suspense>
    );
  }

  // Standalone External .md File Editor window
  if (hash.startsWith('#/external')) {
    const q = new URLSearchParams(hash.split('?')[1] || '');
    const filePath = q.get('path') || '';
    return (
      <Suspense fallback={null}>
        <ExternalMDView filePath={filePath} />
      </Suspense>
    );
  }

  // Always-on-top Pinned Note floating window
  if (hash.startsWith('#/pinned/')) {
    const noteId = decodeURIComponent(hash.slice('#/pinned/'.length).split('?')[0]);
    return (
      <WorkspaceProvider>
        <PinnedNoteShell noteId={noteId} />
      </WorkspaceProvider>
    );
  }

  return (
    <WorkspaceProvider initialRoute={initialMainRoute}>
      <AppShell />
    </WorkspaceProvider>
  );
}

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <RootRouter />
  </React.StrictMode>,
);

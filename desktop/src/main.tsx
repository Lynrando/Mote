import React, { lazy, Suspense } from 'react';
import { createRoot } from 'react-dom/client';
import './styles/mote.css';
import { WorkspaceProvider } from './state/useWorkspace';
import { AppShell } from './components/AppShell';

const QuickNoteView = lazy(() => import('./views/ExternalQuickNote'));
const ExternalMDView = lazy(() => import('./views/ExternalMDView'));
const NoteEditor = lazy(() => import('./editor/NoteEditor'));

function RootRouter() {
  const hash = window.location.hash || '#/';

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
        <div className="mote-app-bg flex h-full flex-col">
          <div className="mote-drag-region h-9 shrink-0 border-b border-[var(--mote-border)]" />
          <div className="min-h-0 flex-1 overflow-hidden">
            <Suspense fallback={<div className="p-6 text-xs text-[var(--mote-muted)]">Loading…</div>}>
              <NoteEditor noteId={noteId} compact />
            </Suspense>
          </div>
        </div>
      </WorkspaceProvider>
    );
  }

  return (
    <WorkspaceProvider>
      <AppShell />
    </WorkspaceProvider>
  );
}

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <RootRouter />
  </React.StrictMode>,
);

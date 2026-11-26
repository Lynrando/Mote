import { useEffect, useState } from 'react';
import { defaultDb, MoteRepository } from './db';
import { NoteEditor } from './editor';
import { YjsManager, type NoteDocSession } from './sync';

const repo = new MoteRepository(defaultDb);
const yjsManager = new YjsManager(repo);

export function App() {
  const [noteId, setNoteId] = useState<string | null>(null);
  const [session, setSession] = useState<NoteDocSession | null>(null);

  useEffect(() => {
    let active = true;
    let currentSession: NoteDocSession | null = null;

    void (async () => {
      await repo.init();
      const notes = await repo.listNotes();
      const target = notes[0] ?? (await repo.createNote({ title: '随手记' }));
      if (!active) return;
      setNoteId(target.id);
      currentSession = await yjsManager.openNote(target.id);
      if (active) {
        setSession(currentSession);
      } else {
        await currentSession.release();
      }
    })();

    return () => {
      active = false;
      if (currentSession) {
        void currentSession.release();
      }
    };
  }, []);

  return (
    <main className="min-h-dvh bg-[#f8f8f7] text-[#1f1f1d] flex items-center justify-center p-6">
      <div className="w-full max-w-[720px] rounded-xl bg-white p-8 shadow-sm">
        <header className="mb-6 flex items-center justify-between">
          <h1 className="text-lg font-medium tracking-tight">Mote</h1>
          <span className="text-xs text-[#6b7280]">Local-first Core Ready</span>
        </header>
        {noteId && session ? (
          <NoteEditor
            noteId={noteId}
            ydoc={session.ydoc}
            remoteUpdateQueue={session.remoteUpdateQueue}
            onProjectionUpdate={(p) => session.updateProjection(p)}
            autoFocus
          />
        ) : (
          <p className="text-sm text-[#9ca3af]">正在加载本地笔记库…</p>
        )}
      </div>
    </main>
  );
}

export default App;

import React from 'react';
import { Eye, EyeOff, FileText, Folder, Layers, Shapes } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';

export default function HiddenSpaceView() {
  const { api, workspace, navigate, refreshWorkspace, pushToast } = useWorkspace();

  const hiddenNotes = (workspace?.notes || []).filter((n) => !n.deleted_at && n.effective_hidden);
  const hiddenFolders = (workspace?.folders || []).filter((f) => !f.deleted_at && f.effective_hidden);
  const hiddenCols = (workspace?.databases || []).filter((d) => !d.deleted_at && d.hidden_at);
  const hiddenBoards = (workspace?.whiteboards || []).filter((w) => !w.deleted_at && !w.is_embedded && w.hidden_at);

  const total = hiddenNotes.length + hiddenFolders.length + hiddenCols.length + hiddenBoards.length;

  return (
    <div data-mote-scroll="primary" className="h-full overflow-y-auto px-6 pb-16 pt-5 md:px-10">
      <div className="mx-auto max-w-4xl">
        <div className="mb-6 flex items-center gap-2.5">
          <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-zinc-500/14 text-[var(--mote-muted)]">
            <EyeOff className="h-5 w-5" />
          </div>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">Hidden Space</h1>
            <p className="text-xs text-[var(--mote-muted)]">Private items kept out of Home and default search.</p>
          </div>
        </div>

        {total === 0 ? (
          <div className="mote-card rounded-2xl py-14 text-center text-sm text-[var(--mote-muted)]">
            No hidden items.
          </div>
        ) : (
          <div className="mote-card divide-y divide-[var(--mote-border)] rounded-2xl">
            {hiddenFolders.map((f) => (
              <div key={f.id} className="flex items-center justify-between px-4 py-3 text-sm">
                <div className="flex items-center gap-2.5">
                  <Folder className="h-4 w-4 text-[var(--mote-muted)]" />
                  <span>{f.name}</span>
                </div>
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      await api.updateFolder(f.id, { hidden: false });
                      await refreshWorkspace();
                      pushToast({
                        kind: 'undo',
                        message: `Unhid folder "${f.name}"`,
                        onUndo: async () => {
                          await api.updateFolder(f.id, { hidden: true });
                          await refreshWorkspace();
                        },
                      });
                    } catch (err) {
                      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                    }
                  }}
                  className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs text-[var(--mote-accent)] cursor-pointer"
                >
                  <Eye className="h-3.5 w-3.5" /> Unhide
                </button>
              </div>
            ))}
            {hiddenNotes.map((n) => (
              <div key={n.id} className="flex items-center justify-between px-4 py-3 text-sm">
                <button
                  type="button"
                  onClick={() => navigate({ kind: 'note', noteId: n.id })}
                  className="flex items-center gap-2.5 hover:text-[var(--mote-accent)] cursor-pointer"
                >
                  <FileText className="h-4 w-4 text-[var(--mote-muted)]" />
                  <span>{n.title || 'Untitled'}</span>
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      await api.updateNote(n.id, { hidden: false });
                      await refreshWorkspace();
                      pushToast({
                        kind: 'undo',
                        message: `Unhid "${n.title || 'Untitled'}"`,
                        onUndo: async () => {
                          await api.updateNote(n.id, { hidden: true });
                          await refreshWorkspace();
                        },
                      });
                    } catch (err) {
                      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                    }
                  }}
                  className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs text-[var(--mote-accent)] cursor-pointer"
                >
                  <Eye className="h-3.5 w-3.5" /> Unhide
                </button>
              </div>
            ))}
            {hiddenCols.map((c) => (
              <div key={c.id} className="flex items-center justify-between px-4 py-3 text-sm">
                <button type="button" onClick={() => navigate({ kind: 'collection', collectionId: c.id })} className="flex items-center gap-2.5 cursor-pointer">
                  <Layers className="h-4 w-4 text-indigo-500" />
                  <span>{c.name}</span>
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      await api.updateCollection(c.id, { hidden: false });
                      await refreshWorkspace();
                      pushToast({
                        kind: 'undo',
                        message: `Unhid "${c.name}"`,
                        onUndo: async () => {
                          await api.updateCollection(c.id, { hidden: true });
                          await refreshWorkspace();
                        },
                      });
                    } catch (err) {
                      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                    }
                  }}
                  className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs text-[var(--mote-accent)] cursor-pointer"
                >
                  <Eye className="h-3.5 w-3.5" /> Unhide
                </button>
              </div>
            ))}
            {hiddenBoards.map((w) => (
              <div key={w.id} className="flex items-center justify-between px-4 py-3 text-sm">
                <button type="button" onClick={() => navigate({ kind: 'whiteboard', whiteboardId: w.id })} className="flex items-center gap-2.5 cursor-pointer">
                  <Shapes className="h-4 w-4 text-emerald-500" />
                  <span>{w.title}</span>
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      await api.updateWhiteboard(w.id, { hidden: false });
                      await refreshWorkspace();
                      pushToast({
                        kind: 'undo',
                        message: `Unhid "${w.title}"`,
                        onUndo: async () => {
                          await api.updateWhiteboard(w.id, { hidden: true });
                          await refreshWorkspace();
                        },
                      });
                    } catch (err) {
                      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                    }
                  }}
                  className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs text-[var(--mote-accent)] cursor-pointer"
                >
                  <Eye className="h-3.5 w-3.5" /> Unhide
                </button>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

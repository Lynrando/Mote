import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronLeft,
  Eye,
  EyeOff,
  FilePlus,
  FileText,
  Folder,
  FolderPlus,
  Layers,
  RotateCcw,
  Search,
  Shapes,
  Trash2,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft } from '../components/TopbarSlot';

type FilterKind = 'all' | 'notes' | 'folders' | 'collections' | 'canvases' | 'trash';

export default function HiddenSpaceView({ useGlobalTopbar = false }: { useGlobalTopbar?: boolean }) {
  const { api, workspace, navigate, refreshWorkspace, pushToast } = useWorkspace();
  const [currentFolderId, setCurrentFolderId] = useState<string | null>(null);
  const [filterKind, setFilterKind] = useState<FilterKind>('all');
  const [search, setSearch] = useState('');
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [folderDraft, setFolderDraft] = useState('');
  const [confirmPurgeTrash, setConfirmPurgeTrash] = useState(false);
  const searchRef = useRef<HTMLInputElement | null>(null);

  // Cmd+F focuses scoped Hidden Search
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const currentFolder = useMemo(
    () => (currentFolderId ? workspace?.folders.find((f) => f.id === currentFolderId && !f.deleted_at) ?? null : null),
    [currentFolderId, workspace?.folders],
  );

  const q = search.trim().toLowerCase();

  const hiddenFolders = useMemo(
    () =>
      (workspace?.folders || []).filter((f) => {
        if (f.deleted_at || !f.effective_hidden) return false;
        if (q) return f.name.toLowerCase().includes(q);
        if (currentFolderId) return f.parent_id === currentFolderId;
        // At root of Hidden Space, show folders whose parent is null or NOT hidden
        const parentHidden = f.parent_id && workspace?.folders.some((p) => p.id === f.parent_id && p.effective_hidden);
        return !parentHidden;
      }),
    [currentFolderId, q, workspace?.folders],
  );

  const hiddenNotes = useMemo(
    () =>
      (workspace?.notes || []).filter((n) => {
        if (n.deleted_at || !n.effective_hidden || n.database_id) return false;
        if (q) return (n.title || '').toLowerCase().includes(q) || (n.excerpt || '').toLowerCase().includes(q);
        if (currentFolderId) return n.folder_id === currentFolderId;
        const parentHidden = n.folder_id && workspace?.folders.some((f) => f.id === n.folder_id && f.effective_hidden);
        return !parentHidden;
      }),
    [currentFolderId, q, workspace?.folders, workspace?.notes],
  );

  const hiddenCols = useMemo(
    () =>
      (workspace?.databases || []).filter(
        (d) => !d.deleted_at && d.hidden_at && (!q || d.name.toLowerCase().includes(q)) && (!currentFolderId || d.folder_id === currentFolderId),
      ),
    [currentFolderId, q, workspace?.databases],
  );

  const hiddenBoards = useMemo(
    () =>
      (workspace?.whiteboards || []).filter(
        (w) =>
          !w.deleted_at &&
          !w.is_embedded &&
          w.hidden_at &&
          (!q || w.title.toLowerCase().includes(q)) &&
          (!currentFolderId || w.folder_id === currentFolderId),
      ),
    [currentFolderId, q, workspace?.whiteboards],
  );

  // Hidden Trash (soft-deleted hidden items)
  const hiddenTrashedNotes = useMemo(
    () => (workspace?.notes || []).filter((n) => n.deleted_at && n.effective_hidden),
    [workspace?.notes],
  );
  const hiddenTrashedFolders = useMemo(
    () => (workspace?.folders || []).filter((f) => f.deleted_at && f.effective_hidden),
    [workspace?.folders],
  );
  const hiddenTrashedCols = useMemo(
    () => (workspace?.databases || []).filter((d) => d.deleted_at && d.hidden_at),
    [workspace?.databases],
  );
  const hiddenTrashedBoards = useMemo(() => {
    const seen = new Set<string>();
    return [...(workspace?.deleted_whiteboards || []), ...(workspace?.whiteboards || [])].filter((w) => {
      if (!w.deleted_at || !w.hidden_at || seen.has(w.id)) return false;
      seen.add(w.id);
      return true;
    });
  }, [workspace?.deleted_whiteboards, workspace?.whiteboards]);

  const hiddenTrashTotal =
    hiddenTrashedNotes.length + hiddenTrashedFolders.length + hiddenTrashedCols.length + hiddenTrashedBoards.length;

  const createHiddenNote = async () => {
    try {
      const created = await api.createNote({ title: '', folder_id: currentFolderId, hidden: true });
      await refreshWorkspace();
      navigate({ kind: 'note', noteId: created.id });
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    }
  };

  const createHiddenCanvas = async () => {
    try {
      const created = await api.createWhiteboard({ title: 'Private Canvas', folder_id: currentFolderId });
      await api.updateWhiteboard(created.id, { hidden: true });
      await refreshWorkspace();
      navigate({ kind: 'whiteboard', whiteboardId: created.id });
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    }
  };

  const commitHiddenFolder = async () => {
    const name = folderDraft.trim();
    setCreatingFolder(false);
    setFolderDraft('');
    if (!name) return;
    try {
      await api.createFolder({ name, parent_id: currentFolderId, hidden: true });
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    }
  };

  const showFolders = filterKind === 'all' || filterKind === 'folders';
  const showNotes = filterKind === 'all' || filterKind === 'notes';
  const showCols = filterKind === 'all' || filterKind === 'collections';
  const showBoards = filterKind === 'all' || filterKind === 'canvases';
  const activeCount =
    (showFolders ? hiddenFolders.length : 0) +
    (showNotes ? hiddenNotes.length : 0) +
    (showCols ? hiddenCols.length : 0) +
    (showBoards ? hiddenBoards.length : 0);

  return (
    <div data-mote-scroll="primary" className={`h-full overflow-y-auto px-6 pb-16 md:px-10 ${useGlobalTopbar ? 'pt-[72px]' : 'pt-5'}`}>
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[13px] text-[var(--mote-muted)]">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Workspace
          </button>
          <span className="opacity-45">›</span>
          <EyeOff className="h-3.5 w-3.5 shrink-0" />
          <span className="font-semibold text-[var(--mote-fg)]">{currentFolder ? currentFolder.name : 'Hidden Space'}</span>
        </div>
      </TopbarLeft>
      <div className="mx-auto max-w-4xl">
        {/* Header & Create Actions */}
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            {currentFolder && (
              <button
                type="button"
                onClick={() => setCurrentFolderId(currentFolder.parent_id ?? null)}
                className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <ChevronLeft className="h-3.5 w-3.5" /> Back
              </button>
            )}
            <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-zinc-500/14 text-[var(--mote-muted)]">
              <EyeOff className="h-5 w-5" />
            </div>
            <div>
              <h1 className="text-2xl font-bold tracking-tight">
                {currentFolder ? currentFolder.name : 'Hidden Space'}
              </h1>
              <p className="text-xs text-[var(--mote-muted)]">Private items kept out of Home, default search, and Graph.</p>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5 text-xs">
            <button
              type="button"
              onClick={() => setCreatingFolder(true)}
              className="inline-flex items-center gap-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 cursor-pointer"
            >
              <FolderPlus className="h-3.5 w-3.5" /> Folder
            </button>
            <button
              type="button"
              onClick={() => void createHiddenCanvas()}
              className="inline-flex items-center gap-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 cursor-pointer"
            >
              <Shapes className="h-3.5 w-3.5" /> Canvas
            </button>
            <button
              type="button"
              onClick={() => void createHiddenNote()}
              className="inline-flex items-center gap-1 rounded-xl bg-[var(--mote-accent)] px-3 py-1.5 font-medium text-white cursor-pointer"
            >
              <FilePlus className="h-3.5 w-3.5" /> Private Note
            </button>
          </div>
        </div>

        {/* Filter Pills + Scoped Hidden Search */}
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-1">
            {(
              [
                ['all', 'All'],
                ['notes', 'Notes'],
                ['folders', 'Folders'],
                ['collections', 'Collections'],
                ['canvases', 'Canvases'],
                ['trash', `Hidden Trash (${hiddenTrashTotal})`],
              ] as const
            ).map(([k, label]) => (
              <button
                key={k}
                type="button"
                onClick={() => setFilterKind(k)}
                className={`rounded-lg px-2.5 py-1 cursor-pointer ${
                  filterKind === k
                    ? 'bg-[var(--mote-accent-soft)] font-semibold text-[var(--mote-accent)]'
                    : 'text-[var(--mote-muted)] hover:bg-zinc-500/8'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          <div className="flex items-center gap-1.5 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1">
            <Search className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            <input
              ref={searchRef}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search Hidden Space (⌘F)…"
              className="w-44 bg-transparent text-xs outline-none"
            />
          </div>
        </div>

        {creatingFolder && (
          <div className="mote-card mb-4 flex items-center gap-2 rounded-xl px-3.5 py-2.5 text-sm">
            <Folder className="h-4 w-4 text-[var(--mote-accent)]" />
            <input
              autoFocus
              value={folderDraft}
              onChange={(e) => setFolderDraft(e.target.value)}
              onBlur={() => void commitHiddenFolder()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void commitHiddenFolder();
                else if (e.key === 'Escape') {
                  setCreatingFolder(false);
                  setFolderDraft('');
                }
              }}
              placeholder="Private folder name…"
              className="flex-1 bg-transparent outline-none"
            />
          </div>
        )}

        {/* Hidden Trash Tab */}
        {filterKind === 'trash' ? (
          <div className="space-y-3 text-xs">
            {hiddenTrashTotal > 0 && (
              <div className="flex items-center justify-between">
                <span className="text-[var(--mote-muted)]">{hiddenTrashTotal} deleted private item(s)</span>
                {!confirmPurgeTrash ? (
                  <button
                    type="button"
                    onClick={() => setConfirmPurgeTrash(true)}
                    className="rounded-lg bg-red-500/12 px-3 py-1 font-medium text-red-600 dark:text-red-400 cursor-pointer"
                  >
                    Empty Hidden Trash
                  </button>
                ) : (
                  <div className="flex items-center gap-2">
                    <span className="text-red-500">Permanently delete all?</span>
                    <button
                      type="button"
                      autoFocus
                      onClick={() => setConfirmPurgeTrash(false)}
                      className="rounded-lg border border-[var(--mote-border)] px-2.5 py-1 cursor-pointer"
                    >
                      Cancel
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        for (const n of hiddenTrashedNotes) await api.deleteNote(n.id, true).catch(() => {});
                        for (const f of hiddenTrashedFolders) await api.deleteFolder(f.id, true).catch(() => {});
                        for (const c of hiddenTrashedCols) await api.deleteCollection(c.id, true).catch(() => {});
                        for (const b of hiddenTrashedBoards) await api.deleteWhiteboard(b.id, true).catch(() => {});
                        setConfirmPurgeTrash(false);
                        await refreshWorkspace();
                        pushToast({ kind: 'success', message: 'Hidden Trash emptied' });
                      }}
                      className="rounded-lg bg-red-600 px-2.5 py-1 font-medium text-white cursor-pointer"
                    >
                      Delete Forever
                    </button>
                  </div>
                )}
              </div>
            )}
            {hiddenTrashTotal === 0 ? (
              <div className="mote-card rounded-2xl py-14 text-center text-sm text-[var(--mote-muted)]">
                Hidden Trash is empty.
              </div>
            ) : (
              <div className="mote-card divide-y divide-[var(--mote-border)] rounded-2xl">
                {hiddenTrashedNotes.map((n) => (
                  <div key={n.id} className="flex items-center justify-between px-4 py-3">
                    <span>{n.title || 'Untitled'} <span className="text-[var(--mote-muted)]">· Note</span></span>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreNote(n.id);
                        await refreshWorkspace();
                      }}
                      className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
                {hiddenTrashedFolders.map((f) => (
                  <div key={f.id} className="flex items-center justify-between px-4 py-3">
                    <span>{f.name} <span className="text-[var(--mote-muted)]">· Folder</span></span>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreFolder(f.id);
                        await refreshWorkspace();
                      }}
                      className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
                {hiddenTrashedCols.map((c) => (
                  <div key={c.id} className="flex items-center justify-between px-4 py-3">
                    <span>{c.name} <span className="text-[var(--mote-muted)]">· Collection</span></span>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreCollection(c.id);
                        await refreshWorkspace();
                      }}
                      className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
                {hiddenTrashedBoards.map((w) => (
                  <div key={w.id} className="flex items-center justify-between px-4 py-3">
                    <span>{w.title} <span className="text-[var(--mote-muted)]">· Canvas</span></span>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreWhiteboard(w.id);
                        await refreshWorkspace();
                      }}
                      className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        ) : activeCount === 0 ? (
          <div className="mote-card rounded-2xl py-14 text-center text-sm text-[var(--mote-muted)]">
            No hidden items {q ? `matching “${search}”` : 'here'}.
          </div>
        ) : (
          <div className="mote-card divide-y divide-[var(--mote-border)] rounded-2xl">
            {showFolders &&
              hiddenFolders.map((f) => (
                <div key={f.id} className="flex items-center justify-between px-4 py-3 text-sm">
                  <button
                    type="button"
                    onClick={() => setCurrentFolderId(f.id)}
                    className="flex items-center gap-2.5 hover:text-[var(--mote-accent)] cursor-pointer"
                  >
                    <Folder className="h-4 w-4 text-[var(--mote-accent)]" />
                    <span className="font-medium">{f.name}</span>
                  </button>
                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      onClick={async () => {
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
                      }}
                      className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs text-[var(--mote-accent)] cursor-pointer"
                    >
                      <Eye className="h-3.5 w-3.5" /> Unhide
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.deleteFolder(f.id);
                        await refreshWorkspace();
                      }}
                      className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))}

            {showNotes &&
              hiddenNotes.map((n) => (
                <div key={n.id} className="flex items-center justify-between px-4 py-3 text-sm">
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'note', noteId: n.id })}
                    className="flex min-w-0 items-center gap-2.5 hover:text-[var(--mote-accent)] cursor-pointer"
                  >
                    <FileText className="h-4 w-4 shrink-0 text-[var(--mote-muted)]" />
                    <span className="truncate">{n.title || 'Untitled'}</span>
                  </button>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <button
                      type="button"
                      onClick={async () => {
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
                      }}
                      className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs text-[var(--mote-accent)] cursor-pointer"
                    >
                      <Eye className="h-3.5 w-3.5" /> Unhide
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.deleteNote(n.id);
                        await refreshWorkspace();
                      }}
                      className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))}

            {showCols &&
              hiddenCols.map((c) => (
                <div key={c.id} className="flex items-center justify-between px-4 py-3 text-sm">
                  <button type="button" onClick={() => navigate({ kind: 'collection', collectionId: c.id })} className="flex items-center gap-2.5 cursor-pointer">
                    <Layers className="h-4 w-4 text-indigo-500" />
                    <span>{c.name}</span>
                  </button>
                  <button
                    type="button"
                    onClick={async () => {
                      await api.updateCollection(c.id, { hidden: false });
                      await refreshWorkspace();
                    }}
                    className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs text-[var(--mote-accent)] cursor-pointer"
                  >
                    <Eye className="h-3.5 w-3.5" /> Unhide
                  </button>
                </div>
              ))}

            {showBoards &&
              hiddenBoards.map((w) => (
                <div key={w.id} className="flex items-center justify-between px-4 py-3 text-sm">
                  <button type="button" onClick={() => navigate({ kind: 'whiteboard', whiteboardId: w.id })} className="flex items-center gap-2.5 cursor-pointer">
                    <Shapes className="h-4 w-4 text-emerald-500" />
                    <span>{w.title}</span>
                  </button>
                  <button
                    type="button"
                    onClick={async () => {
                      await api.updateWhiteboard(w.id, { hidden: false });
                      await refreshWorkspace();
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

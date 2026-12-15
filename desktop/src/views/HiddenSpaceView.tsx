import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  Eye,
  EyeOff,
  FilePlus,
  FileText,
  Folder,
  FolderPlus,
  Layers,
  MoreHorizontal,
  Plus,
  RotateCcw,
  Search,
  Shapes,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { formatRelativeTime } from '../utils/format';

type FilterKind = 'all' | 'folders' | 'notes' | 'canvases' | 'collections' | 'trash';

export default function HiddenSpaceView({ useGlobalTopbar = false }: { useGlobalTopbar?: boolean }) {
  const { api, workspace, navigate, refreshWorkspace, pushToast } = useWorkspace();
  const [currentFolderId, setCurrentFolderId] = useState<string | null>(null);
  const [filterKind, setFilterKind] = useState<FilterKind>('all');
  const [search, setSearch] = useState('');
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [folderDraft, setFolderDraft] = useState('');
  const [confirmPurgeTrash, setConfirmPurgeTrash] = useState(false);
  const [newMenuOpen, setNewMenuOpen] = useState(false);
  const [openRowMenuId, setOpenRowMenuId] = useState<string | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const newMenuRef = useRef<HTMLDivElement | null>(null);

  // Cmd+F focuses scoped Hidden Search
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        searchRef.current?.focus();
      } else if (e.key === 'Escape') {
        setNewMenuOpen(false);
        setOpenRowMenuId(null);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => {
    if (!newMenuOpen && !openRowMenuId) return;
    const onDown = (e: MouseEvent) => {
      if (newMenuOpen && newMenuRef.current && !newMenuRef.current.contains(e.target as Node)) {
        setNewMenuOpen(false);
      }
      if (openRowMenuId) {
        setOpenRowMenuId(null);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [newMenuOpen, openRowMenuId]);

  const folderChain = useMemo(() => {
    const chain: Array<{ id: string; name: string }> = [];
    let cur = currentFolderId;
    const guard = new Set<string>();
    while (cur && !guard.has(cur)) {
      guard.add(cur);
      const found = workspace?.folders.find((f) => f.id === cur && !f.deleted_at);
      if (!found) break;
      chain.unshift({ id: found.id, name: found.name });
      cur = found.parent_id ?? null;
    }
    return chain;
  }, [currentFolderId, workspace?.folders]);

  const currentFolder = folderChain.length > 0 ? folderChain[folderChain.length - 1] : null;

  const q = search.trim().toLowerCase();

  const hiddenFolders = useMemo(
    () =>
      (workspace?.folders || []).filter((f) => {
        if (f.deleted_at || !f.effective_hidden) return false;
        if (q) return f.name.toLowerCase().includes(q);
        if (currentFolderId) return f.parent_id === currentFolderId;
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
        (d) =>
          !d.deleted_at &&
          d.hidden_at &&
          (!q || d.name.toLowerCase().includes(q)) &&
          (!currentFolderId || d.folder_id === currentFolderId),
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

  const totalVisibleAllKinds =
    hiddenFolders.length + hiddenNotes.length + hiddenBoards.length + hiddenCols.length;

  const populatedKindsCount =
    (hiddenFolders.length > 0 ? 1 : 0) +
    (hiddenNotes.length > 0 ? 1 : 0) +
    (hiddenBoards.length > 0 ? 1 : 0) +
    (hiddenCols.length > 0 ? 1 : 0);

  const createHiddenNote = async () => {
    setNewMenuOpen(false);
    try {
      const created = await api.createNote({ title: '', folder_id: currentFolderId, hidden: true });
      await refreshWorkspace();
      navigate({ kind: 'note', noteId: created.id });
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    }
  };

  const createHiddenCanvas = async () => {
    setNewMenuOpen(false);
    try {
      const created = await api.createWhiteboard({ title: 'Private Canvas', folder_id: currentFolderId });
      await api.updateWhiteboard(created.id, { hidden: true });
      await refreshWorkspace();
      navigate({ kind: 'whiteboard', whiteboardId: created.id });
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    }
  };

  const createHiddenCollection = async () => {
    setNewMenuOpen(false);
    try {
      const created = await api.createCollection({ name: 'Private Collection', folder_id: currentFolderId });
      await api.updateCollection(created.id, { hidden: true });
      await refreshWorkspace();
      navigate({ kind: 'collection', collectionId: created.id });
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
    <div
      data-mote-scroll="primary"
      className={`h-full overflow-y-auto px-6 pb-16 md:px-10 ${useGlobalTopbar ? 'pt-[80px]' : 'pt-5'}`}
    >
      {/* 1:1 main Topbar Left: `← Back › [eye-off 13px] Hidden [› folder chain]` */}
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full pr-3.5 pl-2.5 text-[12.5px] text-[var(--mote-muted)]">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ArrowLeft className="h-[13.5px] w-[13.5px]" />
            <span>Back</span>
          </button>
          <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
          <button
            type="button"
            onClick={() => {
              setCurrentFolderId(null);
              if (filterKind === 'trash') setFilterKind('all');
            }}
            className={`inline-flex items-center gap-1.5 cursor-pointer ${
              !currentFolder ? 'font-semibold text-[var(--mote-fg)]' : 'hover:text-[var(--mote-fg)]'
            }`}
          >
            <EyeOff className="h-[13px] w-[13px] shrink-0" />
            <span>Hidden</span>
          </button>
          {folderChain.map((f, idx) => (
            <React.Fragment key={f.id}>
              <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
              <button
                type="button"
                onClick={() => setCurrentFolderId(f.id)}
                className={`max-w-[140px] truncate cursor-pointer ${
                  idx === folderChain.length - 1
                    ? 'font-semibold text-[var(--mote-fg)]'
                    : 'hover:text-[var(--mote-fg)]'
                }`}
              >
                {f.name}
              </button>
            </React.Fragment>
          ))}
        </div>
      </TopbarLeft>

      {/* 1:1 main Topbar Right: single glass pill with `Trash (N)` (when >0) + `+ New` dropdown */}
      <TopbarRight enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag relative inline-flex h-[34px] items-center gap-1 rounded-full px-1.5 text-[12.5px]">
          {hiddenTrashTotal > 0 && (
            <>
              <button
                type="button"
                onClick={() => setFilterKind(filterKind === 'trash' ? 'all' : 'trash')}
                className={`inline-flex h-[26px] items-center gap-1.5 rounded-full px-2.5 transition-colors cursor-pointer ${
                  filterKind === 'trash'
                    ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                    : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                }`}
              >
                <Trash2 className="h-[13px] w-[13px]" />
                <span>Trash ({hiddenTrashTotal})</span>
              </button>
              <span className="h-[14px] w-[0.5px] bg-[var(--mote-border-strong)]" />
            </>
          )}

          <div ref={newMenuRef} className="relative">
            <button
              type="button"
              onClick={() => setNewMenuOpen((v) => !v)}
              className="inline-flex h-[26px] items-center gap-1 rounded-full px-2.5 font-medium text-[var(--mote-fg)] hover:bg-black/[0.06] dark:hover:bg-white/[0.08] cursor-pointer"
            >
              <Plus className="h-[13.5px] w-[13.5px]" />
              <span>New</span>
              <ChevronDown className="h-3 w-3 opacity-60" />
            </button>
            {newMenuOpen && (
              <div className="mote-glass-popover mote-pop-in absolute top-full right-0 z-40 mt-2 w-[184px] rounded-[16px] p-1.5 text-[12.5px]">
                <button
                  type="button"
                  onClick={() => void createHiddenNote()}
                  className="flex w-full items-center gap-2.5 rounded-[10px] px-2.5 py-1.5 text-left font-medium text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <FilePlus className="h-3.5 w-3.5" />
                  <span>Note</span>
                </button>
                <button
                  type="button"
                  onClick={() => void createHiddenCanvas()}
                  className="flex w-full items-center gap-2.5 rounded-[10px] px-2.5 py-1.5 text-left text-[var(--mote-fg)] hover:bg-black/[0.05] dark:hover:bg-white/[0.08] cursor-pointer"
                >
                  <Shapes className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  <span>Canvas</span>
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setNewMenuOpen(false);
                    setCreatingFolder(true);
                  }}
                  className="flex w-full items-center gap-2.5 rounded-[10px] px-2.5 py-1.5 text-left text-[var(--mote-fg)] hover:bg-black/[0.05] dark:hover:bg-white/[0.08] cursor-pointer"
                >
                  <FolderPlus className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  <span>Folder</span>
                </button>
                <button
                  type="button"
                  onClick={() => void createHiddenCollection()}
                  className="flex w-full items-center gap-2.5 rounded-[10px] px-2.5 py-1.5 text-left text-[var(--mote-fg)] hover:bg-black/[0.05] dark:hover:bg-white/[0.08] cursor-pointer"
                >
                  <Layers className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  <span>Collection</span>
                </button>
              </div>
            )}
          </div>
        </div>
      </TopbarRight>

      <div className="mx-auto max-w-[840px]">
        {/* Header Row: bare 20px EyeOff + "Hidden" (22px bold) + count pill Left | 248px search pill Right */}
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <EyeOff className="h-5 w-5 shrink-0 text-[var(--mote-muted)]" />
            <h1 className="text-[22px] font-bold tracking-[-0.02em] text-[var(--mote-fg)]">
              {filterKind === 'trash' ? 'Hidden Trash' : currentFolder ? currentFolder.name : 'Hidden'}
            </h1>
            <span className="rounded-full bg-zinc-500/12 px-2 py-0.5 text-[11.5px] font-medium tabular-nums text-[var(--mote-muted)]">
              {filterKind === 'trash' ? hiddenTrashTotal : totalVisibleAllKinds}
            </span>
          </div>

          <div className="mote-glass-pill flex h-[34px] w-[248px] items-center gap-2 rounded-full px-3">
            <Search className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-muted)]" />
            <input
              ref={searchRef}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search hidden items…"
              className="min-w-0 flex-1 bg-transparent text-[12.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
            />
            {search && (
              <button
                type="button"
                aria-label="Clear search"
                onClick={() => setSearch('')}
                className="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        </div>

        {/* Glass Filter Pills (shown when >= 2 kinds exist or when viewing Trash) */}
        {(populatedKindsCount >= 2 || filterKind === 'trash') && (
          <div className="mb-4 flex flex-wrap items-center gap-1.5">
            <div className="mote-glass-pill inline-flex h-[32px] items-center rounded-full p-[2px] text-[12px]">
              {(
                [
                  ['all', 'All'],
                  ['folders', 'Folders'],
                  ['notes', 'Notes'],
                  ['canvases', 'Canvases'],
                  ['collections', 'Collections'],
                ] as const
              ).map(([k, label]) => (
                <button
                  key={k}
                  type="button"
                  onClick={() => setFilterKind(k)}
                  className={`h-[28px] rounded-full px-3 transition-colors cursor-pointer ${
                    filterKind === k
                      ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                      : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
        )}

        {creatingFolder && (
          <div className="mote-card mb-4 flex items-center gap-2.5 rounded-[18px] px-4 py-3 text-sm">
            <div className="flex h-[30px] w-[30px] items-center justify-center rounded-[8px] bg-blue-500/12 text-blue-600 dark:text-blue-400">
              <Folder className="h-4 w-4" />
            </div>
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
              placeholder="New hidden folder name…"
              className="flex-1 bg-transparent text-[13.5px] outline-none"
            />
          </div>
        )}

        {/* Hidden Trash View */}
        {filterKind === 'trash' ? (
          <div className="space-y-3 text-xs">
            {hiddenTrashTotal > 0 && (
              <div className="flex items-center justify-between">
                <span className="text-[var(--mote-muted)]">{hiddenTrashTotal} deleted private item(s)</span>
                {!confirmPurgeTrash ? (
                  <button
                    type="button"
                    onClick={() => setConfirmPurgeTrash(true)}
                    className="rounded-full bg-red-500/12 px-3.5 py-1.5 font-medium text-red-600 dark:text-red-400 cursor-pointer"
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
                      className="mote-glass-pill rounded-full px-3 py-1 cursor-pointer"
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
                      className="rounded-full bg-red-600 px-3 py-1 font-medium text-white cursor-pointer"
                    >
                      Delete Forever
                    </button>
                  </div>
                )}
              </div>
            )}
            {hiddenTrashTotal === 0 ? (
              <div className="mote-card rounded-[22px] py-16 text-center text-sm text-[var(--mote-muted)]">
                Hidden Trash is empty.
              </div>
            ) : (
              <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
                {hiddenTrashedNotes.map((n) => (
                  <div key={n.id} className="flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-slate-500/12 text-slate-600 dark:text-slate-300">
                        <FileText className="h-4 w-4" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{n.title || 'Untitled'}</div>
                        <div className="text-[11.5px] text-[var(--mote-muted)]">Note</div>
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreNote(n.id);
                        await refreshWorkspace();
                      }}
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
                {hiddenTrashedFolders.map((f) => (
                  <div key={f.id} className="flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-blue-500/12 text-blue-600 dark:text-blue-400">
                        <Folder className="h-4 w-4" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{f.name}</div>
                        <div className="text-[11.5px] text-[var(--mote-muted)]">Folder</div>
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreFolder(f.id);
                        await refreshWorkspace();
                      }}
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
                {hiddenTrashedCols.map((c) => (
                  <div key={c.id} className="flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-purple-500/12 text-purple-600 dark:text-purple-400">
                        <Layers className="h-4 w-4" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{c.name}</div>
                        <div className="text-[11.5px] text-[var(--mote-muted)]">Collection</div>
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreCollection(c.id);
                        await refreshWorkspace();
                      }}
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
                {hiddenTrashedBoards.map((w) => (
                  <div key={w.id} className="flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-amber-500/12 text-amber-600 dark:text-amber-400">
                        <Shapes className="h-4 w-4" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{w.title}</div>
                        <div className="text-[11.5px] text-[var(--mote-muted)]">Canvas</div>
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.restoreWhiteboard(w.id);
                        await refreshWorkspace();
                      }}
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium cursor-pointer"
                    >
                      <RotateCcw className="h-3 w-3" /> Restore
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        ) : activeCount === 0 ? (
          /* 1:1 main Empty State: 52×52 circular icon badge + "No hidden items" + direct CTAs */
          <div className="flex flex-col items-center justify-center py-20 text-center">
            <div className="mb-3.5 flex h-[52px] w-[52px] items-center justify-center rounded-full bg-zinc-500/10 text-[var(--mote-muted)]">
              <EyeOff className="h-6 w-6 opacity-75" />
            </div>
            <h2 className="text-[15px] font-semibold text-[var(--mote-fg)]">
              {q ? `No hidden items matching “${search}”` : 'No hidden items'}
            </h2>
            <p className="mt-1 max-w-sm text-[12.5px] text-[var(--mote-muted)]">
              Private notes, folders, collections, and canvases stay out of Home, default search, and Graph.
            </p>
            {!q && (
              <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
                <button
                  type="button"
                  onClick={() => void createHiddenNote()}
                  className="mote-glass-accent inline-flex h-[34px] items-center gap-1.5 rounded-full px-4 text-[12.5px] font-medium cursor-pointer"
                >
                  <FilePlus className="h-3.5 w-3.5" />
                  New Hidden Note
                </button>
                <button
                  type="button"
                  onClick={() => setCreatingFolder(true)}
                  className="mote-glass-pill inline-flex h-[34px] items-center gap-1.5 rounded-full px-4 text-[12.5px] font-medium text-[var(--mote-fg)] cursor-pointer"
                >
                  <FolderPlus className="h-3.5 w-3.5" />
                  New Hidden Folder
                </button>
              </div>
            )}
          </div>
        ) : (
          /* GlassCard (rounded-[22px]) with min-h-[56px] rows & 34×34 semantic icon badges */
          <div className="mote-card divide-y divide-[var(--mote-border)] rounded-[22px]">
            {showFolders &&
              hiddenFolders.map((f) => (
                <div
                  key={f.id}
                  className="group relative flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5 hover:bg-black/[0.02] dark:hover:bg-white/[0.03]"
                >
                  <button
                    type="button"
                    onClick={() => setCurrentFolderId(f.id)}
                    className="flex min-w-0 flex-1 items-center gap-3 text-left cursor-pointer"
                  >
                    <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-blue-500/12 text-blue-600 dark:text-blue-400">
                      <Folder className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{f.name}</div>
                      <div className="text-[11.5px] text-[var(--mote-muted)]">Folder</div>
                    </div>
                  </button>
                  <div className="flex shrink-0 items-center gap-2">
                    <span className="hidden text-[11.5px] text-[var(--mote-muted)] sm:inline">
                      {formatRelativeTime(f.updated_at)}
                    </span>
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
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                    >
                      <Eye className="h-3.5 w-3.5" /> Unhide
                    </button>
                    <div className="relative">
                      <button
                        type="button"
                        aria-label="Folder actions"
                        onMouseDown={(e) => e.stopPropagation()}
                        onClick={() => setOpenRowMenuId(openRowMenuId === `f:${f.id}` ? null : `f:${f.id}`)}
                        className="inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-black/[0.06] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.08] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                      {openRowMenuId === `f:${f.id}` && (
                        <div
                          onMouseDown={(e) => e.stopPropagation()}
                          className="mote-glass-popover absolute top-full right-0 z-30 mt-1 w-40 rounded-[14px] p-1 text-xs"
                        >
                          <button
                            type="button"
                            onClick={async () => {
                              setOpenRowMenuId(null);
                              await api.deleteFolder(f.id);
                              await refreshWorkspace();
                            }}
                            className="flex w-full items-center gap-2 rounded-[9px] px-2.5 py-1.5 text-left text-red-600 hover:bg-red-500/10 dark:text-red-400 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              ))}

            {showNotes &&
              hiddenNotes.map((n) => (
                <div
                  key={n.id}
                  className="group relative flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5 hover:bg-black/[0.02] dark:hover:bg-white/[0.03]"
                >
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'note', noteId: n.id })}
                    className="flex min-w-0 flex-1 items-center gap-3 text-left cursor-pointer"
                  >
                    <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-slate-500/12 text-slate-600 dark:text-slate-300">
                      <FileText className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{n.title || 'Untitled'}</div>
                      <div className="truncate text-[11.5px] text-[var(--mote-muted)]">
                        {n.excerpt ? n.excerpt : 'Note'}
                      </div>
                    </div>
                  </button>
                  <div className="flex shrink-0 items-center gap-2">
                    <span className="hidden text-[11.5px] text-[var(--mote-muted)] sm:inline">
                      {formatRelativeTime(n.updated_at)}
                    </span>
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
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                    >
                      <Eye className="h-3.5 w-3.5" /> Unhide
                    </button>
                    <div className="relative">
                      <button
                        type="button"
                        aria-label="Note actions"
                        onMouseDown={(e) => e.stopPropagation()}
                        onClick={() => setOpenRowMenuId(openRowMenuId === `n:${n.id}` ? null : `n:${n.id}`)}
                        className="inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-black/[0.06] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.08] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                      {openRowMenuId === `n:${n.id}` && (
                        <div
                          onMouseDown={(e) => e.stopPropagation()}
                          className="mote-glass-popover absolute top-full right-0 z-30 mt-1 w-40 rounded-[14px] p-1 text-xs"
                        >
                          <button
                            type="button"
                            onClick={async () => {
                              setOpenRowMenuId(null);
                              await api.deleteNote(n.id);
                              await refreshWorkspace();
                            }}
                            className="flex w-full items-center gap-2 rounded-[9px] px-2.5 py-1.5 text-left text-red-600 hover:bg-red-500/10 dark:text-red-400 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              ))}

            {showBoards &&
              hiddenBoards.map((w) => (
                <div
                  key={w.id}
                  className="group relative flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5 hover:bg-black/[0.02] dark:hover:bg-white/[0.03]"
                >
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'whiteboard', whiteboardId: w.id })}
                    className="flex min-w-0 flex-1 items-center gap-3 text-left cursor-pointer"
                  >
                    <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-amber-500/12 text-amber-600 dark:text-amber-400">
                      <Shapes className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{w.title}</div>
                      <div className="text-[11.5px] text-[var(--mote-muted)]">Canvas</div>
                    </div>
                  </button>
                  <div className="flex shrink-0 items-center gap-2">
                    <span className="hidden text-[11.5px] text-[var(--mote-muted)] sm:inline">
                      {formatRelativeTime(w.updated_at)}
                    </span>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.updateWhiteboard(w.id, { hidden: false });
                        await refreshWorkspace();
                      }}
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                    >
                      <Eye className="h-3.5 w-3.5" /> Unhide
                    </button>
                    <div className="relative">
                      <button
                        type="button"
                        aria-label="Canvas actions"
                        onMouseDown={(e) => e.stopPropagation()}
                        onClick={() => setOpenRowMenuId(openRowMenuId === `w:${w.id}` ? null : `w:${w.id}`)}
                        className="inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-black/[0.06] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.08] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                      {openRowMenuId === `w:${w.id}` && (
                        <div
                          onMouseDown={(e) => e.stopPropagation()}
                          className="mote-glass-popover absolute top-full right-0 z-30 mt-1 w-40 rounded-[14px] p-1 text-xs"
                        >
                          <button
                            type="button"
                            onClick={async () => {
                              setOpenRowMenuId(null);
                              await api.deleteWhiteboard(w.id);
                              await refreshWorkspace();
                            }}
                            className="flex w-full items-center gap-2 rounded-[9px] px-2.5 py-1.5 text-left text-red-600 hover:bg-red-500/10 dark:text-red-400 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              ))}

            {showCols &&
              hiddenCols.map((c) => (
                <div
                  key={c.id}
                  className="group relative flex min-h-[56px] items-center justify-between gap-3 px-4 py-2.5 hover:bg-black/[0.02] dark:hover:bg-white/[0.03]"
                >
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'collection', collectionId: c.id })}
                    className="flex min-w-0 flex-1 items-center gap-3 text-left cursor-pointer"
                  >
                    <div className="flex h-[34px] w-[34px] shrink-0 items-center justify-center rounded-[9px] bg-purple-500/12 text-purple-600 dark:text-purple-400">
                      <Layers className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{c.name}</div>
                      <div className="text-[11.5px] text-[var(--mote-muted)]">Collection</div>
                    </div>
                  </button>
                  <div className="flex shrink-0 items-center gap-2">
                    <span className="hidden text-[11.5px] text-[var(--mote-muted)] sm:inline">
                      {formatRelativeTime(c.updated_at)}
                    </span>
                    <button
                      type="button"
                      onClick={async () => {
                        await api.updateCollection(c.id, { hidden: false });
                        await refreshWorkspace();
                      }}
                      className="mote-glass-pill inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                    >
                      <Eye className="h-3.5 w-3.5" /> Unhide
                    </button>
                    <div className="relative">
                      <button
                        type="button"
                        aria-label="Collection actions"
                        onMouseDown={(e) => e.stopPropagation()}
                        onClick={() => setOpenRowMenuId(openRowMenuId === `c:${c.id}` ? null : `c:${c.id}`)}
                        className="inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-black/[0.06] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.08] cursor-pointer"
                      >
                        <MoreHorizontal className="h-4 w-4" />
                      </button>
                      {openRowMenuId === `c:${c.id}` && (
                        <div
                          onMouseDown={(e) => e.stopPropagation()}
                          className="mote-glass-popover absolute top-full right-0 z-30 mt-1 w-40 rounded-[14px] p-1 text-xs"
                        >
                          <button
                            type="button"
                            onClick={async () => {
                              setOpenRowMenuId(null);
                              await api.deleteCollection(c.id);
                              await refreshWorkspace();
                            }}
                            className="flex w-full items-center gap-2 rounded-[9px] px-2.5 py-1.5 text-left text-red-600 hover:bg-red-500/10 dark:text-red-400 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" /> Move to Trash
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              ))}
          </div>
        )}
      </div>
    </div>
  );
}

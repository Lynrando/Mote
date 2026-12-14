import React, { useMemo, useState } from 'react';
import {
  CheckSquare,
  FileText,
  Folder,
  FolderPlus,
  Hash,
  Layers,
  LayoutGrid,
  List,
  Plus,
  Shapes,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { formatRelativeTime, tagColorClass } from '../utils/format';

export default function HomeView({
  folderId = null,
  tag = null,
  filter = 'all',
}: {
  folderId?: string | null;
  tag?: string | null;
  filter?: 'all' | 'favorites' | 'tags';
}) {
  const {
    api,
    workspace,
    prefs,
    updatePrefs,
    navigate,
    refreshWorkspace,
    pushToast,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
    prefetchNote,
  } = useWorkspace();

  const [creatingFolder, setCreatingFolder] = useState(false);
  const [folderDraft, setFolderDraft] = useState('');
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [batchMode, setBatchMode] = useState(false);

  const viewMode = prefs.home_view_mode || 'grid';
  const sortMode = prefs.home_sort_mode || 'updated';

  const currentFolder = useMemo(
    () => (folderId ? workspace?.folders.find((f) => f.id === folderId && !f.deleted_at) ?? null : null),
    [folderId, workspace?.folders],
  );

  const subfolders = useMemo(() => {
    if (filter !== 'all' || tag) return [];
    return (workspace?.folders || []).filter(
      (f) => !f.deleted_at && !f.effective_hidden && (f.parent_id ?? null) === (folderId ?? null),
    );
  }, [filter, folderId, tag, workspace?.folders]);

  const collections = useMemo(() => {
    if (filter !== 'all' || tag) return [];
    return (workspace?.databases || []).filter(
      (d) => !d.deleted_at && !d.hidden_at && (d.folder_id ?? null) === (folderId ?? null),
    );
  }, [filter, folderId, tag, workspace?.databases]);

  const whiteboards = useMemo(() => {
    if (tag) return [];
    return (workspace?.whiteboards || []).filter((w) => {
      if (w.deleted_at || w.is_embedded || w.hidden_at) return false;
      if (filter === 'favorites') return Boolean(w.pinned);
      if (filter === 'tags') return false;
      return (w.folder_id ?? null) === (folderId ?? null);
    });
  }, [filter, folderId, tag, workspace?.whiteboards]);

  const notes = useMemo(() => {
    const list = (workspace?.notes || []).filter((n) => {
      if (n.deleted_at || n.effective_hidden || n.database_id) return false;
      if (tag) return n.tags?.includes(tag);
      if (filter === 'favorites') return Boolean(n.pinned);
      if (filter === 'tags') return n.tags?.length > 0;
      return (n.folder_id ?? null) === (folderId ?? null);
    });
    return [...list].sort((a, b) => {
      if (sortMode === 'title') return (a.title || '').localeCompare(b.title || '');
      if (sortMode === 'created') return b.created_at - a.created_at;
      return b.updated_at - a.updated_at;
    });
  }, [filter, folderId, sortMode, tag, workspace?.notes]);

  const commitFolder = async () => {
    const name = folderDraft.trim();
    setCreatingFolder(false);
    setFolderDraft('');
    if (!name) return;
    try {
      await api.createFolder({ name, parent_id: folderId ?? null });
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Create folder failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const toggleSelect = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const handleBatchDelete = async () => {
    const ids = Array.from(selectedIds);
    if (ids.length === 0) return;
    for (const id of ids) {
      await api.deleteNote(id).catch(() => {});
    }
    setSelectedIds(new Set());
    setBatchMode(false);
    await refreshWorkspace();
    pushToast({
      kind: 'undo',
      message: `Moved ${ids.length} item(s) to Trash`,
      onUndo: async () => {
        for (const id of ids) await api.restoreNote(id).catch(() => {});
        await refreshWorkspace();
      },
    });
  };

  const headingTitle = tag
    ? `#${tag}`
    : filter === 'favorites'
      ? 'Favorites'
      : filter === 'tags'
        ? 'Tags'
        : currentFolder
          ? currentFolder.name
          : 'Workspace';

  return (
    <div data-mote-scroll="primary" className="h-full overflow-y-auto px-6 pb-20 pt-5 md:px-10">
      <div className="mx-auto max-w-6xl">
        {/* Header bar */}
        <div className="mb-6 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            {currentFolder && (
              <button
                type="button"
                onClick={() => navigate({ kind: 'home', folderId: currentFolder.parent_id ?? null })}
                className="rounded-lg border border-[var(--mote-border)] px-2 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                ← Back
              </button>
            )}
            <h1 className="text-2xl font-bold tracking-tight">{headingTitle}</h1>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <select
              value={sortMode}
              onChange={(e) => void updatePrefs({ home_sort_mode: e.target.value as 'updated' | 'created' | 'title' | 'manual' })}
              className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 text-xs outline-none cursor-pointer"
            >
              <option value="updated">Sort: Updated</option>
              <option value="created">Sort: Created</option>
              <option value="title">Sort: Title</option>
            </select>

            <div className="flex items-center rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] p-0.5">
              <button
                type="button"
                title="Grid view"
                onClick={() => void updatePrefs({ home_view_mode: 'grid' })}
                className={`rounded-md p-1.5 cursor-pointer ${viewMode === 'grid' ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'}`}
              >
                <LayoutGrid className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                title="List view"
                onClick={() => void updatePrefs({ home_view_mode: 'list' })}
                className={`rounded-md p-1.5 cursor-pointer ${viewMode === 'list' ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'}`}
              >
                <List className="h-3.5 w-3.5" />
              </button>
            </div>

            <button
              type="button"
              onClick={() => {
                setBatchMode((v) => !v);
                setSelectedIds(new Set());
              }}
              className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1.5 text-xs cursor-pointer ${
                batchMode
                  ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                  : 'border-[var(--mote-border)] bg-[var(--mote-card)] text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
              }`}
            >
              <CheckSquare className="h-3.5 w-3.5" />
              Select
            </button>

            <button
              type="button"
              onClick={() => setCreatingFolder(true)}
              className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 text-xs hover:border-[var(--mote-border-strong)] cursor-pointer"
            >
              <FolderPlus className="h-3.5 w-3.5" />
              Folder
            </button>

            <button
              type="button"
              onClick={() => void createAndOpenCollection({ folderId })}
              className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 text-xs hover:border-[var(--mote-border-strong)] cursor-pointer"
            >
              <Layers className="h-3.5 w-3.5" />
              Collection
            </button>

            <button
              type="button"
              onClick={() => void createAndOpenWhiteboard({ folderId })}
              className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 text-xs hover:border-[var(--mote-border-strong)] cursor-pointer"
            >
              <Shapes className="h-3.5 w-3.5" />
              Canvas
            </button>

            <button
              type="button"
              onClick={() => void createAndOpenNote({ folderId })}
              className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent)] px-3 py-1.5 text-xs font-medium text-white hover:opacity-90 cursor-pointer"
            >
              <Plus className="h-3.5 w-3.5" />
              New Note
            </button>
          </div>
        </div>

        {/* Batch action bar */}
        {batchMode && selectedIds.size > 0 && (
          <div className="mote-glass mb-4 flex items-center justify-between rounded-xl px-4 py-2 text-xs">
            <span className="font-medium">{selectedIds.size} selected</span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => void handleBatchDelete()}
                className="inline-flex items-center gap-1 rounded-lg bg-red-500/15 px-2.5 py-1 font-medium text-red-600 dark:text-red-400 cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" />
                Move to Trash
              </button>
              <button
                type="button"
                onClick={() => {
                  setSelectedIds(new Set());
                  setBatchMode(false);
                }}
                className="rounded-lg p-1 text-[var(--mote-muted)] cursor-pointer"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        )}

        {/* Tags overview bar when in tags filter */}
        {filter === 'tags' && (
          <div className="mb-6 flex flex-wrap gap-2">
            {(workspace?.tags || []).map((t) => (
              <div
                key={t.id}
                className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium ${tagColorClass(t.label)}`}
              >
                <button
                  type="button"
                  onClick={() => navigate({ kind: 'home', tag: t.label })}
                  className="inline-flex items-center gap-1 cursor-pointer"
                >
                  <Hash className="h-3 w-3" />
                  <span>{t.label}</span>
                  <span className="opacity-65">({t.count})</span>
                </button>
                <button
                  type="button"
                  title={`Delete tag #${t.label}`}
                  onClick={async () => {
                    await api.deleteTag(t.label);
                    await refreshWorkspace();
                    pushToast({ kind: 'success', message: `Removed tag #${t.label}` });
                  }}
                  className="ml-0.5 opacity-60 hover:opacity-100 cursor-pointer"
                >
                  <X className="h-3 w-3" />
                </button>
              </div>
            ))}
          </div>
        )}

        {/* Inline zero-persistence folder draft */}
        {creatingFolder && (
          <div className="mote-card mb-4 flex items-center gap-2 rounded-xl px-3.5 py-2.5">
            <Folder className="h-4 w-4 text-[var(--mote-accent)]" />
            <input
              autoFocus
              value={folderDraft}
              onChange={(e) => setFolderDraft(e.target.value)}
              onBlur={() => void commitFolder()}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void commitFolder();
                else if (e.key === 'Escape') {
                  setCreatingFolder(false);
                  setFolderDraft('');
                }
              }}
              placeholder="Folder name…"
              className="flex-1 bg-transparent text-sm outline-none"
            />
          </div>
        )}

        {/* Frosted Folder Pockets */}
        {subfolders.length > 0 && (
          <section className="mb-7">
            <div className="mb-2.5 text-xs font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Folders
            </div>
            <div className="grid grid-cols-2 gap-3.5 sm:grid-cols-3 lg:grid-cols-4">
              {subfolders.map((f) => {
                const count = (workspace?.notes || []).filter((n) => !n.deleted_at && n.folder_id === f.id).length;
                return (
                  <div
                    key={f.id}
                    onClick={() => navigate({ kind: 'home', folderId: f.id })}
                    className="mote-card group relative cursor-pointer rounded-2xl p-4 transition-transform hover:-translate-y-0.5 hover:border-[var(--mote-accent)]"
                  >
                    <div className="flex items-start justify-between">
                      <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
                        <Folder className="h-5 w-5" />
                      </div>
                      <button
                        type="button"
                        title="Move folder to Trash"
                        onClick={async (e) => {
                          e.stopPropagation();
                          await api.deleteFolder(f.id);
                          await refreshWorkspace();
                          pushToast({
                            kind: 'undo',
                            message: `Moved folder "${f.name}" to Trash`,
                            onUndo: async () => {
                              await api.restoreFolder(f.id);
                              await refreshWorkspace();
                            },
                          });
                        }}
                        className="rounded-md p-1 text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 hover:text-red-500 cursor-pointer"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                    <div className="mt-3 truncate text-sm font-semibold">{f.name}</div>
                    <div className="mt-0.5 text-xs text-[var(--mote-muted)]">{count} notes</div>
                  </div>
                );
              })}
            </div>
          </section>
        )}

        {/* Collections & Canvases row */}
        {(collections.length > 0 || whiteboards.length > 0) && (
          <section className="mb-7">
            <div className="mb-2.5 text-xs font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Collections & Canvases
            </div>
            <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
              {collections.map((c) => {
                const rowCount = (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === c.id).length;
                return (
                  <div
                    key={c.id}
                    onClick={() => navigate({ kind: 'collection', collectionId: c.id })}
                    className="mote-card group cursor-pointer rounded-2xl p-4 transition-transform hover:-translate-y-0.5 hover:border-[var(--mote-accent)]"
                  >
                    <div className="flex items-center justify-between">
                      <div className="flex items-center gap-2.5 min-w-0">
                        <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-indigo-500/12 text-indigo-500">
                          <Layers className="h-4.5 w-4.5" />
                        </div>
                        <div className="min-w-0">
                          <div className="truncate text-sm font-semibold">{c.name}</div>
                          <div className="text-xs text-[var(--mote-muted)]">{rowCount} records</div>
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={async (e) => {
                          e.stopPropagation();
                          await api.deleteCollection(c.id);
                          await refreshWorkspace();
                          pushToast({
                            kind: 'undo',
                            message: `Moved Collection "${c.name}" to Trash`,
                            onUndo: async () => {
                              await api.restoreCollection(c.id);
                              await refreshWorkspace();
                            },
                          });
                        }}
                        className="rounded-md p-1 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-red-500 cursor-pointer"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                );
              })}

              {whiteboards.map((w) => (
                <div
                  key={w.id}
                  onClick={() => navigate({ kind: 'whiteboard', whiteboardId: w.id })}
                  className="mote-card group cursor-pointer overflow-hidden rounded-2xl transition-transform hover:-translate-y-0.5 hover:border-[var(--mote-accent)]"
                >
                  <div className="flex h-24 items-center justify-center border-b border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-2">
                    {w.thumbnail_svg ? (
                      <div className="h-full w-full [&>svg]:h-full [&>svg]:w-full" dangerouslySetInnerHTML={{ __html: w.thumbnail_svg }} />
                    ) : (
                      <Shapes className="h-7 w-7 text-[var(--mote-muted)]/40" />
                    )}
                  </div>
                  <div className="flex items-center justify-between px-3.5 py-2.5">
                    <div className="min-w-0">
                      <div className="truncate text-sm font-semibold">{w.title}</div>
                      <div className="text-[11px] text-[var(--mote-muted)]">{w.element_count} elements</div>
                    </div>
                    <button
                      type="button"
                      onClick={async (e) => {
                        e.stopPropagation();
                        await api.deleteWhiteboard(w.id);
                        await refreshWorkspace();
                        pushToast({
                          kind: 'undo',
                          message: `Moved Canvas "${w.title}" to Trash`,
                          onUndo: async () => {
                            await api.restoreWhiteboard(w.id);
                            await refreshWorkspace();
                          },
                        });
                      }}
                      className="rounded-md p-1 text-[var(--mote-muted)] opacity-0 group-hover:opacity-100 hover:text-red-500 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          </section>
        )}

        {/* Notes Grid / List */}
        <section>
          <div className="mb-2.5 text-xs font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            Notes ({notes.length})
          </div>

          {notes.length === 0 ? (
            <div className="mote-card flex flex-col items-center justify-center rounded-2xl py-16 text-center">
              <FileText className="h-9 w-9 text-[var(--mote-muted)]/40" />
              <p className="mt-3 text-sm text-[var(--mote-muted)]">No notes here yet.</p>
              <button
                type="button"
                onClick={() => void createAndOpenNote({ folderId })}
                className="mt-4 inline-flex items-center gap-1.5 rounded-xl bg-[var(--mote-accent)] px-4 py-2 text-xs font-medium text-white cursor-pointer"
              >
                <Plus className="h-3.5 w-3.5" />
                Create your first note
              </button>
            </div>
          ) : viewMode === 'list' ? (
            <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-2xl">
              {notes.map((n) => (
                <div
                  key={n.id}
                  onMouseEnter={() => void prefetchNote(n.id)}
                  onClick={(e) => {
                    if (batchMode) {
                      toggleSelect(n.id);
                    } else {
                      navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey });
                    }
                  }}
                  style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 56px' }}
                  className="flex cursor-pointer items-center justify-between gap-4 px-4 py-3 hover:bg-[var(--mote-accent-soft)]/50"
                >
                  <div className="flex min-w-0 items-center gap-3">
                    {batchMode && (
                      <input type="checkbox" checked={selectedIds.has(n.id)} onChange={() => toggleSelect(n.id)} onClick={(e) => e.stopPropagation()} />
                    )}
                    <FileText className="h-4 w-4 shrink-0 text-[var(--mote-muted)]" />
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate text-sm font-medium">{n.title || 'Untitled'}</span>
                        {n.pinned && <Star className="h-3.5 w-3.5 shrink-0 text-amber-500" fill="currentColor" />}
                      </div>
                      {n.excerpt && <div className="truncate text-xs text-[var(--mote-muted)]">{n.excerpt}</div>}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    {n.tags?.slice(0, 2).map((t) => (
                      <span key={t} className={`rounded-full border px-2 py-0.5 text-[11px] ${tagColorClass(t)}`}>
                        #{t}
                      </span>
                    ))}
                    <span className="w-16 text-right text-xs text-[var(--mote-muted)]">{formatRelativeTime(n.updated_at)}</span>
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
              {notes.map((n) => (
                <div
                  key={n.id}
                  onMouseEnter={() => void prefetchNote(n.id)}
                  onClick={(e) => {
                    if (batchMode) {
                      toggleSelect(n.id);
                    } else {
                      navigate({ kind: 'note', noteId: n.id }, { split: e.metaKey || e.ctrlKey });
                    }
                  }}
                  style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 176px' }}
                  className={`mote-card group flex h-44 cursor-pointer flex-col justify-between rounded-2xl p-4 transition-transform hover:-translate-y-0.5 ${
                    selectedIds.has(n.id) ? 'ring-2 ring-[var(--mote-accent)]' : 'hover:border-[var(--mote-accent)]'
                  }`}
                >
                  <div className="min-h-0 flex-1 overflow-hidden">
                    <div className="flex items-start justify-between gap-2">
                      <h3 className="line-clamp-1 text-sm font-semibold">{n.title || 'Untitled'}</h3>
                      {n.pinned && <Star className="h-3.5 w-3.5 shrink-0 text-amber-500" fill="currentColor" />}
                    </div>
                    <p className="mt-1.5 line-clamp-4 text-xs leading-relaxed text-[var(--mote-muted)]">
                      {n.excerpt || 'Empty note'}
                    </p>
                  </div>
                  <div className="mt-2 flex items-center justify-between gap-2 pt-2 border-t border-[var(--mote-border)]">
                    <div className="flex items-center gap-1 overflow-hidden">
                      {n.tags?.slice(0, 2).map((t) => (
                        <span key={t} className={`truncate rounded-full border px-1.5 py-0.5 text-[10px] ${tagColorClass(t)}`}>
                          #{t}
                        </span>
                      ))}
                    </div>
                    <span className="shrink-0 text-[11px] text-[var(--mote-muted)]">{formatRelativeTime(n.updated_at)}</span>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}

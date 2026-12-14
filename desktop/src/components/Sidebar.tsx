import React, { useEffect, useMemo, useState } from 'react';
import {
  ChevronRight,
  EyeOff,
  FileText,
  Folder,
  Globe,
  Hash,
  Home,
  Layers,
  PanelLeftClose,
  Plus,
  Search,
  Settings,
  Shapes,
  Star,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { IS_MAC, modKey } from '../utils/format';

export function Sidebar({
  floating,
  onMouseLeave,
}: {
  floating: boolean;
  onMouseLeave?: () => void;
}) {
  const {
    workspace,
    prefs,
    desktopSettings,
    route,
    vaults,
    dataDir,
    updatePrefs,
    navigate,
    setCommandPaletteOpen,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
    switchVault,
    prefetchNote,
  } = useWorkspace();

  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(prefs.expanded_folder_ids || []));
  const [vaultMenuOpen, setVaultMenuOpen] = useState(false);

  useEffect(() => {
    if (!vaultMenuOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setVaultMenuOpen(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [vaultMenuOpen]);

  const folders = useMemo(
    () => (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden),
    [workspace?.folders],
  );
  const collections = useMemo(
    () => (workspace?.databases || []).filter((d) => !d.deleted_at && !d.hidden_at),
    [workspace?.databases],
  );
  const boards = useMemo(
    () => (workspace?.whiteboards || []).filter((w) => !w.deleted_at && !w.is_embedded && !w.hidden_at),
    [workspace?.whiteboards],
  );
  const rootFolders = useMemo(() => folders.filter((f) => !f.parent_id), [folders]);

  const toggleExpand = (id: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      void updatePrefs({ expanded_folder_ids: Array.from(next) });
      return next;
    });
  };

  const renderFolderTree = (parentId: string | null, depth: number) => {
    const children = folders.filter((f) => (f.parent_id ?? null) === parentId);
    return children.map((f) => {
      const hasKids = folders.some((k) => k.parent_id === f.id);
      const isOpen = expanded.has(f.id);
      const active = route.kind === 'home' && route.folderId === f.id;
      return (
        <div key={f.id}>
          <div
            style={{ paddingLeft: `${depth * 12 + 8}px` }}
            onClick={() => navigate({ kind: 'home', folderId: f.id })}
            className={`group flex cursor-pointer items-center gap-1.5 rounded-lg py-1.5 pr-2 text-xs ${
              active ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
            }`}
          >
            <button
              type="button"
              onClick={(e) => {
                e.stopPropagation();
                toggleExpand(f.id);
              }}
              className={`rounded p-0.5 text-[var(--mote-muted)] ${hasKids ? 'visible' : 'invisible'}`}
            >
              <ChevronRight className={`h-3 w-3 transition-transform ${isOpen ? 'rotate-90' : ''}`} />
            </button>
            <Folder className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
            <span className="truncate flex-1">{f.name}</span>
          </div>
          {isOpen && renderFolderTree(f.id, depth + 1)}
        </div>
      );
    });
  };

  return (
    <aside
      onMouseLeave={onMouseLeave}
      style={{ width: prefs.sidebar_width || 224 }}
      className={`mote-no-print flex flex-col select-none ${
        floating
          ? 'mote-glass fixed top-12 left-3 bottom-3 z-40 rounded-2xl shadow-2xl'
          : `mote-chrome h-full shrink-0 border-r border-[var(--mote-border)] ${IS_MAC ? 'pt-10' : 'pt-2'}`
      }`}
    >
      {/* Vault header & quick search */}
      <div className="px-3 pt-2.5 pb-2">
        <div className="relative flex items-center justify-between gap-1">
          <button
            type="button"
            onClick={() => setVaultMenuOpen((v) => !v)}
            className="flex min-w-0 items-center gap-1.5 rounded-lg px-2 py-1 text-left text-xs font-semibold hover:bg-zinc-500/8 cursor-pointer"
          >
            <span className="truncate">{vaults?.current_name || 'Mote Vault'}</span>
          </button>
          <button
            type="button"
            title={`Toggle sidebar (${modKey('CmdOrCtrl+\\')})`}
            onClick={() => void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed })}
            className="rounded-lg p-1 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <PanelLeftClose className="h-3.5 w-3.5" />
          </button>

          {vaultMenuOpen && (
            <div className="mote-glass absolute left-0 top-full z-50 mt-1 w-60 rounded-xl p-1.5 shadow-xl text-xs">
              <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                Switch Vault
              </div>
              {(vaults?.recent || []).map((v) => (
                <button
                  key={v.path}
                  type="button"
                  onClick={() => {
                    setVaultMenuOpen(false);
                    void switchVault(v.path);
                  }}
                  className="block w-full truncate rounded-lg px-2 py-1.5 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  {v.name} {v.path === dataDir ? '✓' : ''}
                </button>
              ))}
              <button
                type="button"
                onClick={async () => {
                  setVaultMenuOpen(false);
                  const chosen = await window.moteDesktop?.pickFolder('Open or Create Vault');
                  if (chosen) await switchVault(chosen);
                }}
                className="mt-1 block w-full rounded-lg border-t border-[var(--mote-border)] px-2 py-1.5 text-left text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
              >
                + Open Folder…
              </button>
            </div>
          )}
        </div>

        <button
          type="button"
          onClick={() => setCommandPaletteOpen(true)}
          className="mt-2 flex w-full items-center justify-between rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)]/70 px-2.5 py-1.5 text-xs text-[var(--mote-muted)] hover:border-[var(--mote-border-strong)] cursor-pointer"
        >
          <span className="inline-flex items-center gap-1.5">
            <Search className="h-3.5 w-3.5" />
            Search…
          </span>
          <kbd className="font-mono text-[10px]">{modKey('CmdOrCtrl+K')}</kbd>
        </button>
      </div>

      {/* Primary Nav */}
      <div className="flex-1 overflow-y-auto px-2 py-1 space-y-4">
        <div className="space-y-0.5 text-xs">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'home' && !route.folderId && !route.tag && (!route.filter || route.filter === 'all')
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Home className="h-3.5 w-3.5" /> Workspace
          </button>
          <button
            type="button"
            onClick={() => navigate({ kind: 'home', filter: 'favorites' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'home' && route.filter === 'favorites'
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Star className="h-3.5 w-3.5" /> Favorites
          </button>
          <button
            type="button"
            onClick={() => navigate({ kind: 'home', filter: 'tags' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'home' && route.filter === 'tags'
                ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                : 'hover:bg-zinc-500/8'
            }`}
          >
            <Hash className="h-3.5 w-3.5" /> Tags
          </button>
          <button
            type="button"
            onClick={() => navigate({ kind: 'graph' })}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
              route.kind === 'graph' ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
            }`}
          >
            <Globe className="h-3.5 w-3.5" /> Knowledge Graph
          </button>
          {desktopSettings.show_hidden_in_sidebar && (
            <button
              type="button"
              onClick={() => navigate({ kind: 'hidden' })}
              className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 cursor-pointer ${
                route.kind === 'hidden' ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
              }`}
            >
              <EyeOff className="h-3.5 w-3.5" /> Hidden Space
            </button>
          )}
        </div>

        {/* Folders */}
        {rootFolders.length > 0 && (
          <div>
            <div className="mb-1 px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Folders
            </div>
            {renderFolderTree(null, 0)}
          </div>
        )}

        {/* Collections */}
        <div>
          <div className="mb-1 flex items-center justify-between px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            <span>Collections</span>
            <button type="button" onClick={() => void createAndOpenCollection()} className="hover:text-[var(--mote-fg)] cursor-pointer">
              <Plus className="h-3 w-3" />
            </button>
          </div>
          {collections.map((c) => (
            <button
              key={c.id}
              type="button"
              onClick={() => navigate({ kind: 'collection', collectionId: c.id })}
              className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                route.kind === 'collection' && route.collectionId === c.id
                  ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'hover:bg-zinc-500/8'
              }`}
            >
              <Layers className="h-3.5 w-3.5 shrink-0 text-indigo-500" />
              <span className="truncate">{c.name}</span>
            </button>
          ))}
        </div>

        {/* Canvases */}
        <div>
          <div className="mb-1 flex items-center justify-between px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            <span>Canvases</span>
            <button type="button" onClick={() => void createAndOpenWhiteboard()} className="hover:text-[var(--mote-fg)] cursor-pointer">
              <Plus className="h-3 w-3" />
            </button>
          </div>
          {boards.map((b) => (
            <button
              key={b.id}
              type="button"
              onClick={() => navigate({ kind: 'whiteboard', whiteboardId: b.id })}
              className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                route.kind === 'whiteboard' && route.whiteboardId === b.id
                  ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'hover:bg-zinc-500/8'
              }`}
            >
              <Shapes className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
              <span className="truncate">{b.title}</span>
            </button>
          ))}
        </div>

        {/* Recent Notes */}
        {(prefs.recent_note_ids || []).length > 0 && (
          <div>
            <div className="mb-1 px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Recent
            </div>
            {(prefs.recent_note_ids || []).slice(0, 6).map((rid) => {
              const n = workspace?.notes.find((x) => !x.deleted_at && !x.effective_hidden && x.id === rid);
              if (!n) return null;
              return (
                <button
                  key={n.id}
                  type="button"
                  onMouseEnter={() => void prefetchNote(n.id)}
                  onClick={() => navigate({ kind: 'note', noteId: n.id })}
                  className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                    route.kind === 'note' && route.noteId === n.id
                      ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                      : 'hover:bg-zinc-500/8'
                  }`}
                >
                  <FileText className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                  <span className="truncate">{n.title || 'Untitled'}</span>
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* Footer: New Note + Settings */}
      <div className="flex items-center justify-between border-t border-[var(--mote-border)] p-2.5 text-xs">
        <button
          type="button"
          onClick={() => void createAndOpenNote()}
          className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--mote-accent)] px-2.5 py-1.5 font-medium text-white hover:opacity-90 cursor-pointer"
        >
          <Plus className="h-3.5 w-3.5" /> New Note
        </button>
        <button
          type="button"
          title={`Settings (${modKey('CmdOrCtrl+,')})`}
          onClick={() => navigate({ kind: 'settings' })}
          className="rounded-lg p-1.5 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <Settings className="h-4 w-4" />
        </button>
      </div>
    </aside>
  );
}

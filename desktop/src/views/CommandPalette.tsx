import React, { useEffect, useMemo, useState } from 'react';
import {
  Columns2,
  EyeOff,
  FilePlus,
  FileText,
  Folder,
  Globe,
  Hash,
  Layers,
  Search,
  Settings,
  Shapes,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { SearchHit } from '../types/mote';

interface PaletteEntry {
  id: string;
  label: string;
  subtitle?: string;
  icon: React.ReactNode;
  run: (split: boolean) => void;
}

export function CommandPalette() {
  const {
    api,
    workspace,
    prefs,
    commandPaletteOpen,
    commandPaletteInitial,
    setCommandPaletteOpen,
    navigate,
    toggleSplit,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
  } = useWorkspace();

  const [query, setQuery] = useState(commandPaletteInitial);
  const [hits, setHits] = useState<SearchHit[]>([]);
  const [sel, setSel] = useState(0);

  useEffect(() => {
    if (commandPaletteOpen) {
      setQuery(commandPaletteInitial);
      setSel(0);
    }
  }, [commandPaletteOpen, commandPaletteInitial]);

  useEffect(() => {
    if (!commandPaletteOpen) return;
    const trimmed = query.trim();
    if (!trimmed || trimmed.startsWith('>')) {
      setHits([]);
      return;
    }
    const timer = setTimeout(() => {
      void api
        .search(trimmed, { mode: 'hybrid', limit: 20 })
        .then((res) => setHits(res.notes || res.results || []))
        .catch(() => setHits([]));
    }, 90);
    return () => clearTimeout(timer);
  }, [api, commandPaletteOpen, query]);

  const commands: PaletteEntry[] = useMemo(
    () => [
      {
        id: 'cmd-new-note',
        label: 'New Note',
        subtitle: 'Create a blank note',
        icon: <FilePlus className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => void createAndOpenNote(),
      },
      {
        id: 'cmd-new-col',
        label: 'New Collection',
        subtitle: 'Create a multi-view database',
        icon: <Layers className="h-4 w-4 text-indigo-500" />,
        run: () => void createAndOpenCollection(),
      },
      {
        id: 'cmd-new-board',
        label: 'New Canvas',
        subtitle: 'Create an infinite vector whiteboard',
        icon: <Shapes className="h-4 w-4 text-emerald-500" />,
        run: () => void createAndOpenWhiteboard(),
      },
      {
        id: 'cmd-graph',
        label: 'Open Knowledge Graph',
        subtitle: 'Visualize linked notes & canvases',
        icon: <Globe className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => navigate({ kind: 'graph' }),
      },
      {
        id: 'cmd-split',
        label: 'Toggle Side-by-Side Split View',
        subtitle: 'Open two documents simultaneously',
        icon: <Columns2 className="h-4 w-4" />,
        run: () => toggleSplit(),
      },
      {
        id: 'cmd-hidden',
        label: 'Open Hidden Space',
        subtitle: 'View private hidden items',
        icon: <EyeOff className="h-4 w-4" />,
        run: () => navigate({ kind: 'hidden' }),
      },
      {
        id: 'cmd-settings',
        label: 'Open Settings',
        subtitle: 'Appearance, Vaults, Encrypted Sync, Trash',
        icon: <Settings className="h-4 w-4" />,
        run: () => navigate({ kind: 'settings' }),
      },
    ],
    [createAndOpenCollection, createAndOpenNote, createAndOpenWhiteboard, navigate, toggleSplit],
  );

  const entries: PaletteEntry[] = useMemo(() => {
    const trimmed = query.trim();
    if (trimmed.startsWith('>')) {
      const cq = trimmed.slice(1).trim().toLowerCase();
      return commands.filter((c) => !cq || c.label.toLowerCase().includes(cq) || (c.subtitle || '').toLowerCase().includes(cq));
    }
    if (!trimmed) {
      const recent: PaletteEntry[] = [];
      for (const rid of prefs.recent_note_ids || []) {
        const n = workspace?.notes.find((x) => !x.deleted_at && !x.effective_hidden && x.id === rid);
        if (n) {
          recent.push({
            id: `rec-${n.id}`,
            label: n.title || 'Untitled',
            subtitle: n.excerpt || 'Recent note',
            icon: <FileText className="h-4 w-4 text-[var(--mote-muted)]" />,
            run: (split) => navigate({ kind: 'note', noteId: n.id }, { split }),
          });
        }
      }
      return [...recent.slice(0, 5), ...commands];
    }

    const qLower = trimmed.toLowerCase();
    const out: PaletteEntry[] = hits.map((h) => ({
      id: `hit-${h.id}`,
      label: h.title || 'Untitled',
      subtitle: h.snippet || h.excerpt || 'Note',
      icon: <FileText className="h-4 w-4 text-[var(--mote-accent)]" />,
      run: (split) => navigate({ kind: 'note', noteId: h.id }, { split }),
    }));

    for (const c of workspace?.databases || []) {
      if (!c.deleted_at && !c.hidden_at && c.name.toLowerCase().includes(qLower)) {
        out.push({
          id: `col-${c.id}`,
          label: c.name,
          subtitle: 'Collection',
          icon: <Layers className="h-4 w-4 text-indigo-500" />,
          run: (split) => navigate({ kind: 'collection', collectionId: c.id }, { split }),
        });
      }
    }
    for (const w of workspace?.whiteboards || []) {
      if (!w.deleted_at && !w.is_embedded && !w.hidden_at && w.title.toLowerCase().includes(qLower)) {
        out.push({
          id: `wb-${w.id}`,
          label: w.title,
          subtitle: 'Canvas',
          icon: <Shapes className="h-4 w-4 text-emerald-500" />,
          run: (split) => navigate({ kind: 'whiteboard', whiteboardId: w.id }, { split }),
        });
      }
    }
    for (const f of workspace?.folders || []) {
      if (!f.deleted_at && !f.effective_hidden && f.name.toLowerCase().includes(qLower)) {
        out.push({
          id: `fld-${f.id}`,
          label: f.name,
          subtitle: 'Folder',
          icon: <Folder className="h-4 w-4 text-[var(--mote-accent)]" />,
          run: () => navigate({ kind: 'home', folderId: f.id }),
        });
      }
    }
    for (const t of workspace?.tags || []) {
      if (t.label.toLowerCase().includes(qLower)) {
        out.push({
          id: `tag-${t.id}`,
          label: `#${t.label}`,
          subtitle: `${t.count} notes`,
          icon: <Hash className="h-4 w-4 text-[var(--mote-muted)]" />,
          run: () => navigate({ kind: 'home', tag: t.label }),
        });
      }
    }
    return out.slice(0, 14);
  }, [commands, hits, navigate, prefs.recent_note_ids, query, workspace]);

  useEffect(() => {
    setSel(0);
  }, [entries.length]);

  if (!commandPaletteOpen) return null;

  return (
    <div
      className="fixed inset-0 z-[65] flex items-start justify-center bg-black/35 pt-[14vh] backdrop-blur-[2px]"
      onClick={() => setCommandPaletteOpen(false)}
    >
      <div
        className="mote-glass w-[92vw] max-w-xl overflow-hidden rounded-2xl shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2.5 border-b border-[var(--mote-border)] px-4 py-3">
          <Search className="h-4 w-4 text-[var(--mote-muted)]" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                setCommandPaletteOpen(false);
              } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSel((i) => (entries.length ? (i + 1) % entries.length : 0));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSel((i) => (entries.length ? (i - 1 + entries.length) % entries.length : 0));
              } else if (e.key === 'Enter' && entries[sel]) {
                e.preventDefault();
                entries[sel].run(e.metaKey || e.ctrlKey);
                setCommandPaletteOpen(false);
              }
            }}
            placeholder="Search notes, collections, canvases, or type > for commands…"
            className="flex-1 bg-transparent text-sm outline-none"
          />
          <kbd className="rounded bg-zinc-500/15 px-1.5 py-0.5 font-mono text-[10px] text-[var(--mote-muted)]">ESC</kbd>
        </div>

        <div className="max-h-80 overflow-y-auto p-1.5">
          {entries.length === 0 ? (
            <div className="py-10 text-center text-xs text-[var(--mote-muted)]">No matching items</div>
          ) : (
            entries.map((entry, idx) => (
              <button
                key={entry.id}
                ref={(el) => {
                  if (idx === sel && el) el.scrollIntoView({ block: 'nearest' });
                }}
                type="button"
                onMouseEnter={() => setSel(idx)}
                onClick={(e) => {
                  entry.run(e.metaKey || e.ctrlKey);
                  setCommandPaletteOpen(false);
                }}
                className={`flex w-full items-center gap-3 rounded-xl px-3 py-2 text-left cursor-pointer ${
                  idx === sel ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/8'
                }`}
              >
                {entry.icon}
                <div className="min-w-0 flex-1">
                  <div className="truncate text-sm font-medium">{entry.label}</div>
                  {entry.subtitle && <div className="truncate text-[11px] text-[var(--mote-muted)]">{entry.subtitle}</div>}
                </div>
              </button>
            ))
          )}
        </div>
      </div>
    </div>
  );
}

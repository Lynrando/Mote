import React, { useEffect, useMemo, useState } from 'react';
import type { JSONContent } from '@tiptap/react';
import {
  ArrowLeftRight,
  Columns2,
  Compass,
  Download,
  EyeOff,
  FileCode2,
  FilePlus,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  Globe,
  Hash,
  Heading,
  Keyboard,
  Layers,
  LayoutTemplate,
  Link2,
  Moon,
  PanelLeft,
  Search,
  Settings,
  Shapes,
  Sun,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { AppRoute, NoteDetail, SearchHit, Template } from '../types/mote';
import { modKey } from '../utils/format';

type PaletteSection =
  | 'Recent'
  | 'Commands'
  | 'Headings'
  | 'Notes'
  | 'Collections'
  | 'Canvases'
  | 'Folders'
  | 'Tags'
  | 'Templates';

interface PaletteEntry {
  id: string;
  section: PaletteSection;
  label: string;
  subtitle?: string;
  shortcut?: string;
  icon: React.ReactNode;
  run: (split: boolean) => void;
}

interface ExtractedHeading {
  noteId: string;
  noteTitle: string;
  text: string;
  level: number;
}

function flattenText(node: JSONContent | undefined): string {
  if (!node) return '';
  if (typeof node.text === 'string') return node.text;
  if (!Array.isArray(node.content)) return '';
  return node.content.map(flattenText).join('');
}

function extractHeadingsFromDoc(note: NoteDetail): ExtractedHeading[] {
  const out: ExtractedHeading[] = [];
  const walk = (node: JSONContent | undefined) => {
    if (!node) return;
    if (node.type === 'heading' || node.type === 'toggleHeadingSummary') {
      const text = flattenText(node).trim();
      if (text) {
        out.push({
          noteId: note.id,
          noteTitle: note.title || 'Untitled',
          text,
          level: Number(node.attrs?.level || 2),
        });
      }
      return;
    }
    if (Array.isArray(node.content)) {
      for (const child of node.content) walk(child);
    }
  };
  walk(note.content_json ?? undefined);
  return out;
}

function buildRouteDeepLink(route: AppRoute): string {
  if (route.kind === 'note') {
    const base = `mote://note/${route.noteId}`;
    return route.heading ? `${base}#${encodeURIComponent(route.heading)}` : base;
  }
  if (route.kind === 'collection') {
    const params = new URLSearchParams();
    if (route.viewId) params.set('view', route.viewId);
    if (route.recordId) params.set('row', route.recordId);
    const qs = params.toString();
    return `mote://collection/${route.collectionId}${qs ? `?${qs}` : ''}`;
  }
  if (route.kind === 'whiteboard') return `mote://board/${route.whiteboardId}`;
  if (route.kind === 'graph') return route.focusId ? `mote://graph?note=${route.focusId}` : 'mote://graph';
  if (route.kind === 'hidden') return 'mote://hidden';
  if (route.kind === 'settings') return 'mote://settings';
  return 'mote://home';
}

export function CommandPalette() {
  const {
    api,
    workspace,
    prefs,
    dataDir,
    isDark,
    route,
    splitRoute,
    commandPaletteOpen,
    commandPaletteInitial,
    setCommandPaletteOpen,
    setShortcutsOpen,
    navigate,
    toggleSplit,
    closeSplit,
    swapSplitPanes,
    updatePrefs,
    switchVault,
    refreshWorkspace,
    pushToast,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
    getNoteCached,
    prefetchNote,
  } = useWorkspace();

  const [query, setQuery] = useState(commandPaletteInitial);
  const [hits, setHits] = useState<SearchHit[]>([]);
  const [activeNoteHeadings, setActiveNoteHeadings] = useState<ExtractedHeading[]>([]);
  const [sel, setSel] = useState(0);

  useEffect(() => {
    if (commandPaletteOpen) {
      setQuery(commandPaletteInitial);
      setSel(0);
    }
  }, [commandPaletteOpen, commandPaletteInitial]);

  // Preload headings from active note and recent cached notes when palette opens
  useEffect(() => {
    if (!commandPaletteOpen) return;
    let cancelled = false;

    const collect = (extraNote?: NoteDetail | null) => {
      const seenNotes = new Set<string>();
      const collected: ExtractedHeading[] = [];
      const addNote = (n: NoteDetail | null | undefined) => {
        if (!n || seenNotes.has(n.id)) return;
        seenNotes.add(n.id);
        collected.push(...extractHeadingsFromDoc(n));
      };
      if (extraNote) addNote(extraNote);
      if (route.kind === 'note') addNote(getNoteCached(route.noteId));
      if (splitRoute?.kind === 'note') addNote(getNoteCached(splitRoute.noteId));
      for (const rid of prefs.recent_note_ids || []) {
        addNote(getNoteCached(rid));
      }
      if (!cancelled) setActiveNoteHeadings(collected);
    };

    collect();
    if (route.kind === 'note' && !getNoteCached(route.noteId)) {
      void prefetchNote(route.noteId).then((detail) => collect(detail));
    }
    return () => {
      cancelled = true;
    };
  }, [commandPaletteOpen, getNoteCached, prefetchNote, prefs.recent_note_ids, route, splitRoute]);

  useEffect(() => {
    if (!commandPaletteOpen) return;
    const trimmed = query.trim();
    if (!trimmed || trimmed.startsWith('>') || trimmed.startsWith('#')) {
      setHits([]);
      return;
    }
    const timer = setTimeout(() => {
      void api
        .search(trimmed, { mode: 'hybrid', limit: 16 })
        .then((res) => setHits(res.notes || res.results || []))
        .catch(() => setHits([]));
    }, 90);
    return () => clearTimeout(timer);
  }, [api, commandPaletteOpen, query]);

  const noteTemplates: Template[] = useMemo(() => {
    const raw = workspace?.note_templates || workspace?.templates || [];
    return raw.filter((t) => !t.database_id);
  }, [workspace?.note_templates, workspace?.templates]);

  const commands: PaletteEntry[] = useMemo(() => {
    const list: PaletteEntry[] = [
      {
        id: 'cmd-new-note',
        section: 'Commands',
        label: 'New Note',
        subtitle: 'Create a blank note',
        shortcut: modKey('CmdOrCtrl+N'),
        icon: <FilePlus className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => void createAndOpenNote(),
      },
      {
        id: 'cmd-new-folder',
        section: 'Commands',
        label: 'New Folder',
        subtitle: 'Create a workspace folder',
        icon: <FolderPlus className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => {
          void api
            .createFolder({ name: 'New Folder' })
            .then(async (f) => {
              await refreshWorkspace();
              navigate({ kind: 'home', folderId: f.id });
              pushToast({ kind: 'success', message: 'Folder created' });
            })
            .catch((err) => pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) }));
        },
      },
      {
        id: 'cmd-new-col',
        section: 'Commands',
        label: 'New Collection',
        subtitle: 'Create a multi-view database',
        icon: <Layers className="h-4 w-4 text-indigo-500" />,
        run: () => void createAndOpenCollection(),
      },
      {
        id: 'cmd-new-board',
        section: 'Commands',
        label: 'New Canvas',
        subtitle: 'Create an infinite vector whiteboard',
        icon: <Shapes className="h-4 w-4 text-emerald-500" />,
        run: () => void createAndOpenWhiteboard(),
      },
      {
        id: 'cmd-graph',
        section: 'Commands',
        label: 'Open Knowledge Graph',
        subtitle: 'Visualize linked notes, collections & canvases',
        icon: <Globe className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () =>
          navigate({
            kind: 'graph',
            focusId: route.kind === 'note' ? route.noteId : undefined,
          }),
      },
      {
        id: 'cmd-toggle-theme',
        section: 'Commands',
        label: isDark ? 'Switch to Light Theme' : 'Switch to Dark Theme',
        subtitle: `Current: ${prefs.theme_mode}`,
        icon: isDark ? <Sun className="h-4 w-4 text-amber-400" /> : <Moon className="h-4 w-4 text-indigo-500" />,
        run: () => void updatePrefs({ theme_mode: isDark ? 'light' : 'dark' }),
      },
      {
        id: 'cmd-toggle-sidebar',
        section: 'Commands',
        label: prefs.sidebar_collapsed ? 'Show Sidebar' : 'Hide Sidebar',
        subtitle: 'Toggle navigation tree',
        shortcut: modKey('CmdOrCtrl+\\'),
        icon: <PanelLeft className="h-4 w-4" />,
        run: () => void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed }),
      },
      {
        id: 'cmd-split',
        section: 'Commands',
        label: 'Toggle Side-by-Side Split View',
        subtitle: 'Open two documents simultaneously',
        shortcut: modKey('CmdOrCtrl+Alt+\\'),
        icon: <Columns2 className="h-4 w-4" />,
        run: () => toggleSplit(),
      },
    ];

    if (splitRoute) {
      list.push(
        {
          id: 'cmd-swap-split',
          section: 'Commands',
          label: 'Swap Split Panes',
          subtitle: 'Switch primary and secondary panes',
          icon: <ArrowLeftRight className="h-4 w-4" />,
          run: () => swapSplitPanes(),
        },
        {
          id: 'cmd-close-split',
          section: 'Commands',
          label: 'Close Split View',
          subtitle: 'Return to single pane',
          icon: <X className="h-4 w-4" />,
          run: () => closeSplit(),
        },
      );
    }

    list.push(
      {
        id: 'cmd-hidden',
        section: 'Commands',
        label: 'Open Hidden Space',
        subtitle: 'View private hidden items',
        shortcut: modKey('CmdOrCtrl+Shift+H'),
        icon: <EyeOff className="h-4 w-4" />,
        run: () => navigate({ kind: 'hidden' }),
      },
      {
        id: 'cmd-trash',
        section: 'Commands',
        label: 'Open Trash',
        subtitle: 'Review or restore deleted items',
        icon: <Trash2 className="h-4 w-4" />,
        run: () => navigate({ kind: 'settings', tab: 'trash' }),
      },
      {
        id: 'cmd-settings',
        section: 'Commands',
        label: 'Open Settings',
        subtitle: 'Appearance, Vaults, Encrypted Sync, Updates',
        shortcut: modKey('CmdOrCtrl+,'),
        icon: <Settings className="h-4 w-4" />,
        run: () => navigate({ kind: 'settings' }),
      },
      {
        id: 'cmd-shortcuts',
        section: 'Commands',
        label: 'Keyboard Shortcuts',
        subtitle: 'View all keyboard shortcuts',
        shortcut: modKey('CmdOrCtrl+/'),
        icon: <Keyboard className="h-4 w-4" />,
        run: () => setShortcutsOpen(true),
      },
      {
        id: 'cmd-export-zip',
        section: 'Commands',
        label: 'Export Workspace Backup (.zip)',
        subtitle: 'Save a full lossless archive of this vault',
        icon: <Download className="h-4 w-4" />,
        run: () => {
          void api
            .exportZipBlob(false)
            .then(async (bytes) => {
              const saved = await window.moteDesktop?.saveFile({
                title: 'Export Workspace Backup',
                defaultPath: 'mote-backup.zip',
                content: bytes,
                filters: [{ name: 'ZIP Archive', extensions: ['zip'] }],
              });
              if (saved) pushToast({ kind: 'success', message: 'Backup exported' });
            })
            .catch((err) => pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) }));
        },
      },
      {
        id: 'cmd-open-md',
        section: 'Commands',
        label: 'Open Markdown File…',
        subtitle: 'Open an external .md file in a standalone window',
        shortcut: modKey('CmdOrCtrl+O'),
        icon: <FileCode2 className="h-4 w-4" />,
        run: () => {
          void window.moteDesktop?.openExternalMarkdown();
        },
      },
      {
        id: 'cmd-switch-vault',
        section: 'Commands',
        label: 'Switch Vault…',
        subtitle: dataDir || '~/.mote',
        icon: <FolderOpen className="h-4 w-4" />,
        run: () => {
          void window.moteDesktop?.pickFolder('Choose Mote Vault Folder', dataDir).then((chosen) => {
            if (chosen) void switchVault(chosen);
          });
        },
      },
      {
        id: 'cmd-copy-deeplink',
        section: 'Commands',
        label: 'Copy Current Deep Link',
        subtitle: buildRouteDeepLink(route),
        icon: <Link2 className="h-4 w-4" />,
        run: () => {
          const link = buildRouteDeepLink(route);
          void navigator.clipboard.writeText(link);
          pushToast({ kind: 'success', message: `Copied ${link}` });
        },
      },
      {
        id: 'cmd-replay-onboarding',
        section: 'Commands',
        label: 'Replay Welcome Setup',
        subtitle: 'Re-open appearance, sync, and import wizard',
        icon: <Compass className="h-4 w-4" />,
        run: () => window.dispatchEvent(new CustomEvent('mote:replay-onboarding')),
      },
    );

    for (const tpl of noteTemplates) {
      list.push({
        id: `cmd-tpl-${tpl.id}`,
        section: 'Templates',
        label: `New from Template: ${tpl.name}`,
        subtitle: tpl.description || 'Create note from template',
        icon: <LayoutTemplate className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: (split) => {
          void api
            .instantiateTemplate(tpl.id)
            .then(async (created) => {
              await refreshWorkspace();
              navigate({ kind: 'note', noteId: created.id }, { split });
            })
            .catch((err) => pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) }));
        },
      });
    }

    return list;
  }, [
    api,
    closeSplit,
    createAndOpenCollection,
    createAndOpenNote,
    createAndOpenWhiteboard,
    dataDir,
    isDark,
    navigate,
    noteTemplates,
    prefs.sidebar_collapsed,
    prefs.theme_mode,
    pushToast,
    refreshWorkspace,
    route,
    setShortcutsOpen,
    splitRoute,
    swapSplitPanes,
    switchVault,
    toggleSplit,
    updatePrefs,
  ]);

  const entries: PaletteEntry[] = useMemo(() => {
    const trimmed = query.trim();

    // Command mode (`>`)
    if (trimmed.startsWith('>')) {
      const cq = trimmed.slice(1).trim().toLowerCase();
      return commands.filter(
        (c) => !cq || c.label.toLowerCase().includes(cq) || (c.subtitle || '').toLowerCase().includes(cq),
      );
    }

    // Heading jump mode (`#`)
    if (trimmed.startsWith('#')) {
      const hq = trimmed.slice(1).trim().toLowerCase();
      return activeNoteHeadings
        .filter((h) => !hq || h.text.toLowerCase().includes(hq) || h.noteTitle.toLowerCase().includes(hq))
        .slice(0, 20)
        .map((h, idx) => ({
          id: `hdg-${h.noteId}-${idx}`,
          section: 'Headings' as const,
          label: h.text,
          subtitle: `H${h.level} · ${h.noteTitle}`,
          icon: <Heading className="h-4 w-4 text-[var(--mote-accent)]" />,
          run: (split) => navigate({ kind: 'note', noteId: h.noteId, heading: h.text }, { split }),
        }));
    }

    // Empty query: Recent notes + primary commands
    if (!trimmed) {
      const recent: PaletteEntry[] = [];
      for (const rid of prefs.recent_note_ids || []) {
        const n = workspace?.notes.find((x) => !x.deleted_at && !x.effective_hidden && x.id === rid);
        if (n) {
          recent.push({
            id: `rec-${n.id}`,
            section: 'Recent',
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
    const out: PaletteEntry[] = [];

    // 1. Notes (hybrid search)
    for (const h of hits.slice(0, 8)) {
      out.push({
        id: `hit-${h.id}`,
        section: 'Notes',
        label: h.title || 'Untitled',
        subtitle: h.snippet || h.excerpt || 'Note',
        icon: <FileText className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: (split) => navigate({ kind: 'note', noteId: h.id }, { split }),
      });
    }

    // 2. Headings across cached notes
    for (const h of activeNoteHeadings
      .filter((item) => item.text.toLowerCase().includes(qLower))
      .slice(0, 4)) {
      out.push({
        id: `hdg-q-${h.noteId}-${h.text}`,
        section: 'Headings',
        label: h.text,
        subtitle: `H${h.level} · ${h.noteTitle}`,
        icon: <Heading className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: (split) => navigate({ kind: 'note', noteId: h.noteId, heading: h.text }, { split }),
      });
    }

    // 3. Collections
    for (const c of workspace?.databases || []) {
      if (!c.deleted_at && !c.hidden_at && c.name.toLowerCase().includes(qLower)) {
        out.push({
          id: `col-${c.id}`,
          section: 'Collections',
          label: c.name,
          subtitle: 'Collection',
          icon: <Layers className="h-4 w-4 text-indigo-500" />,
          run: (split) => navigate({ kind: 'collection', collectionId: c.id }, { split }),
        });
      }
    }

    // 4. Canvases
    for (const w of workspace?.whiteboards || []) {
      if (!w.deleted_at && !w.is_embedded && !w.hidden_at && w.title.toLowerCase().includes(qLower)) {
        out.push({
          id: `wb-${w.id}`,
          section: 'Canvases',
          label: w.title,
          subtitle: 'Canvas',
          icon: <Shapes className="h-4 w-4 text-emerald-500" />,
          run: (split) => navigate({ kind: 'whiteboard', whiteboardId: w.id }, { split }),
        });
      }
    }

    // 5. Folders
    for (const f of workspace?.folders || []) {
      if (!f.deleted_at && !f.effective_hidden && f.name.toLowerCase().includes(qLower)) {
        out.push({
          id: `fld-${f.id}`,
          section: 'Folders',
          label: f.name,
          subtitle: 'Folder',
          icon: <Folder className="h-4 w-4 text-[var(--mote-accent)]" />,
          run: () => navigate({ kind: 'home', folderId: f.id }),
        });
      }
    }

    // 6. Tags
    for (const t of workspace?.tags || []) {
      if (t.label.toLowerCase().includes(qLower)) {
        out.push({
          id: `tag-${t.id}`,
          section: 'Tags',
          label: `#${t.label}`,
          subtitle: `${t.count} notes`,
          icon: <Hash className="h-4 w-4 text-[var(--mote-muted)]" />,
          run: () => navigate({ kind: 'home', tag: t.label }),
        });
      }
    }

    // 7. Matching Commands & Templates
    for (const cmd of commands) {
      if (cmd.label.toLowerCase().includes(qLower) || (cmd.subtitle || '').toLowerCase().includes(qLower)) {
        out.push(cmd);
      }
    }

    return out.slice(0, 24);
  }, [activeNoteHeadings, commands, hits, navigate, prefs.recent_note_ids, query, workspace]);

  useEffect(() => {
    setSel(0);
  }, [entries.length, query]);

  if (!commandPaletteOpen) return null;

  return (
    <div
      className="fixed inset-0 z-[65] flex items-start justify-center bg-black/35 pt-[12vh] backdrop-blur-[2px]"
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
            placeholder="Search notes, > commands, # headings, collections, templates…"
            className="flex-1 bg-transparent text-sm outline-none"
          />
          <kbd className="rounded bg-zinc-500/15 px-1.5 py-0.5 font-mono text-[10px] text-[var(--mote-muted)]">ESC</kbd>
        </div>

        <div className="max-h-96 overflow-y-auto p-1.5">
          {entries.length === 0 ? (
            <div className="py-10 text-center text-xs text-[var(--mote-muted)]">
              {query.trim().startsWith('#')
                ? 'No headings found in open or recent notes'
                : 'No matching items'}
            </div>
          ) : (
            entries.map((entry, idx) => {
              const showSection = idx === 0 || entries[idx - 1].section !== entry.section;
              return (
                <React.Fragment key={entry.id}>
                  {showSection && (
                    <div
                      className={`px-3 pb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)] ${
                        idx > 0 ? 'mt-2 border-t border-[var(--mote-border)] pt-2' : 'pt-1'
                      }`}
                    >
                      {entry.section}
                    </div>
                  )}
                  <button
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
                      {entry.subtitle && (
                        <div className="truncate text-[11px] text-[var(--mote-muted)]">{entry.subtitle}</div>
                      )}
                    </div>
                    {entry.shortcut && (
                      <kbd className="shrink-0 rounded border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--mote-muted)]">
                        {entry.shortcut}
                      </kbd>
                    )}
                  </button>
                </React.Fragment>
              );
            })
          )}
        </div>

        <div className="flex items-center justify-between border-t border-[var(--mote-border)] px-4 py-1.5 text-[10px] text-[var(--mote-muted)]">
          <div className="flex items-center gap-3">
            <span>
              <code className="font-mono">&gt;</code> commands
            </span>
            <span>
              <code className="font-mono">#</code> headings
            </span>
          </div>
          <span>
            <kbd className="font-mono">{modKey('CmdOrCtrl+↵')}</kbd> open in split
          </span>
        </div>
      </div>
    </div>
  );
}

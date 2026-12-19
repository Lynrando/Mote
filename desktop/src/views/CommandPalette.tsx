import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Command } from 'cmdk';
import type { JSONContent } from '@tiptap/react';
import {
  ArrowLeftRight,
  Blocks,
  Brain,
  Columns2,
  Compass,
  Download,
  EyeOff,
  FileCode2,
  FilePlus,
  Files,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  Hash,
  Heading,
  Inbox,
  Keyboard,
  Layers,
  Link2,
  Moon,
  PanelLeft,
  RefreshCw,
  Search,
  Settings,
  Shapes,
  Share2,
  Sun,
  Trash2,
  Wrench,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';
import { SYS_COLLECTION_MEMORY_ID } from '../types/mote';
import type { AppRoute, NoteDetail, SearchHit, Template } from '../types/mote';
import { modKey } from '../utils/format';
import { formatShortcutDisplay } from '../utils/shortcuts';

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
  if (route.kind === 'inbox') return 'mote://inbox';
  if (route.kind === 'skills') return 'mote://skills';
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
    setLintModalOpen,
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
  const [selectedValue, setSelectedValue] = useState('');
  const [hits, setHits] = useState<SearchHit[]>([]);
  const [activeNoteHeadings, setActiveNoteHeadings] = useState<ExtractedHeading[]>([]);
  const splitModRef = useRef(false);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (commandPaletteOpen) {
      setQuery(commandPaletteInitial);
      splitModRef.current = false;
      requestAnimationFrame(() => inputRef.current?.focus());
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
        shortcut: formatShortcutDisplay('new_note', prefs.shortcuts) || undefined,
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
          const targetFolderId = route.kind === 'home' ? route.folderId ?? null : null;
          try {
            sessionStorage.setItem('mote:pending-new-folder', '1');
          } catch {
            // ignore storage errors
          }
          navigate({ kind: 'home', folderId: targetFolderId }, { split: false });
          window.setTimeout(() => {
            window.dispatchEvent(new CustomEvent('mote:start-new-folder'));
          }, 0);
        },
      },
      {
        id: 'cmd-new-col',
        section: 'Commands',
        label: 'New Collection',
        subtitle: 'Create a multi-view database',
        icon: <Layers className="h-4 w-4 text-purple-500" />,
        run: () => void createAndOpenCollection(),
      },
      {
        id: 'cmd-new-board',
        section: 'Commands',
        label: 'New Canvas',
        subtitle: 'Create an infinite vector whiteboard',
        icon: <Shapes className="h-4 w-4 text-amber-500" />,
        run: () => void createAndOpenWhiteboard(),
      },
      {
        id: 'cmd-inbox',
        section: 'Commands',
        label: 'Open Inbox',
        subtitle: 'Quick capture stream with automatic expiry',
        icon: <Inbox className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => navigate({ kind: 'inbox' }),
      },
      {
        id: 'cmd-skills',
        section: 'Commands',
        label: 'Open Skills Hub',
        subtitle: 'Edit Mote & custom AI Agent Skills and sync to apps',
        icon: <Blocks className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => navigate({ kind: 'skills' }),
      },
      {
        id: 'cmd-sync-skills',
        section: 'Commands',
        label: 'Sync Skills to Apps',
        subtitle: 'Push enabled Skills to configured external AI agent directories',
        icon: <RefreshCw className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => {
          void api
            .syncSkills({})
            .then((res) => {
              const synced = res.results.filter((r) => r.status === 'installed' || r.status === 'updated').length;
              pushToast({ kind: 'success', message: `Skills sync complete (${synced} updated)` });
            })
            .catch((err) =>
              pushToast({ kind: 'error', message: `Skills sync failed: ${err instanceof Error ? err.message : String(err)}` }),
            );
        },
      },
      {
        id: 'cmd-memory',
        section: 'Commands',
        label: 'Open Agent Memory',
        subtitle: 'Unified cross-agent memory collection (Claude, Cursor, Codex, Antigravity)',
        icon: <Brain className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => navigate({ kind: 'collection', collectionId: SYS_COLLECTION_MEMORY_ID }),
      },
      {
        id: 'cmd-lint',
        section: 'Commands',
        label: 'Lint Workspace',
        subtitle: 'Check broken links, unlinked mentions, duplicates, tag drift & stale items',
        icon: <Wrench className="h-4 w-4 text-[var(--mote-accent)]" />,
        run: () => setLintModalOpen(true),
      },
      {
        id: 'cmd-graph',
        section: 'Commands',
        label: 'Open Graph',
        subtitle: 'Knowledge graph of linked notes, collections & canvases',
        icon: <Share2 className="h-4 w-4 text-[var(--mote-accent)]" />,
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
        shortcut: formatShortcutDisplay('toggle_sidebar', prefs.shortcuts) || undefined,
        icon: <PanelLeft className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => void updatePrefs({ sidebar_collapsed: !prefs.sidebar_collapsed }),
      },
      {
        id: 'cmd-split',
        section: 'Commands',
        label: 'Toggle Side-by-Side Split View',
        subtitle: 'Open two documents simultaneously',
        shortcut: formatShortcutDisplay('toggle_split', prefs.shortcuts) || undefined,
        icon: <Columns2 className="h-4 w-4 text-[var(--mote-muted)]" />,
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
          icon: <ArrowLeftRight className="h-4 w-4 text-[var(--mote-muted)]" />,
          run: () => swapSplitPanes(),
        },
        {
          id: 'cmd-close-split',
          section: 'Commands',
          label: 'Close Split View',
          subtitle: 'Return to single pane',
          icon: <X className="h-4 w-4 text-[var(--mote-muted)]" />,
          run: () => closeSplit(),
        },
      );
    }

    list.push(
      {
        id: 'cmd-hidden',
        section: 'Commands',
        label: 'Open Hidden',
        subtitle: 'View private hidden space items',
        shortcut: formatShortcutDisplay('hidden_space', prefs.shortcuts) || undefined,
        icon: <EyeOff className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => navigate({ kind: 'hidden' }),
      },
      {
        id: 'cmd-trash',
        section: 'Commands',
        label: 'Open Trash',
        subtitle: 'Review or restore deleted items',
        icon: <Trash2 className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => navigate({ kind: 'settings', tab: 'trash' }),
      },
      {
        id: 'cmd-settings',
        section: 'Commands',
        label: 'Open Settings',
        subtitle: 'Appearance, Sync & Data, Shortcuts, Trash',
        shortcut: formatShortcutDisplay('open_settings', prefs.shortcuts) || undefined,
        icon: <Settings className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => navigate({ kind: 'settings' }),
      },
      {
        id: 'cmd-shortcuts',
        section: 'Commands',
        label: 'Keyboard Shortcuts',
        subtitle: 'View all keyboard shortcuts',
        shortcut: formatShortcutDisplay('open_shortcuts', prefs.shortcuts) || undefined,
        icon: <Keyboard className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => setShortcutsOpen(true),
      },
      {
        id: 'cmd-export-zip',
        section: 'Commands',
        label: 'Export Workspace Backup (.zip)',
        subtitle: 'Save a full lossless archive of this vault',
        icon: <Download className="h-4 w-4 text-[var(--mote-muted)]" />,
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
        icon: <FileCode2 className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => {
          void window.moteDesktop?.openExternalMarkdown();
        },
      },
      {
        id: 'cmd-switch-vault',
        section: 'Commands',
        label: 'Switch Workspace…',
        subtitle: dataDir || '~/.mote',
        icon: <FolderOpen className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => {
          void window.moteDesktop?.pickFolder('Open or Create Workspace Folder', dataDir).then((chosen) => {
            if (chosen) void switchVault(chosen);
          });
        },
      },
      {
        id: 'cmd-copy-deeplink',
        section: 'Commands',
        label: 'Copy Current Deep Link',
        subtitle: buildRouteDeepLink(route),
        icon: <Link2 className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => {
          const link = buildRouteDeepLink(route);
          void navigator.clipboard
            .writeText(link)
            .then(() => pushToast({ kind: 'success', message: `Copied ${link}` }))
            .catch(() => pushToast({ kind: 'error', message: 'Could not copy link to clipboard' }));
        },
      },
      {
        id: 'cmd-replay-onboarding',
        section: 'Commands',
        label: 'Replay Welcome Setup',
        subtitle: 'Re-open appearance, sync, and import wizard',
        icon: <Compass className="h-4 w-4 text-[var(--mote-muted)]" />,
        run: () => window.dispatchEvent(new CustomEvent('mote:replay-onboarding')),
      },
    );

    for (const tpl of noteTemplates) {
      list.push({
        id: `cmd-tpl-${tpl.id}`,
        section: 'Templates',
        label: `New from Template: ${tpl.name}`,
        subtitle: tpl.description || 'Create note from template',
        icon: <Files className="h-4 w-4 text-[var(--mote-accent)]" />,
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

    if (trimmed.startsWith('>')) {
      const cq = trimmed.slice(1).trim().toLowerCase();
      return commands.filter(
        (c) => !cq || c.label.toLowerCase().includes(cq) || (c.subtitle || '').toLowerCase().includes(cq),
      );
    }

    if (trimmed.startsWith('#')) {
      const hq = trimmed.slice(1).trim().toLowerCase();
      const out: PaletteEntry[] = [];
      for (const t of workspace?.tags || []) {
        if (!hq || t.label.toLowerCase().includes(hq)) {
          out.push({
            id: `tag-prefix-${t.id}`,
            section: 'Tags',
            label: `#${t.label}`,
            subtitle: `${t.count} note${t.count === 1 ? '' : 's'}`,
            icon: <Hash className="h-4 w-4 text-[var(--mote-muted)]" />,
            run: () => navigate({ kind: 'home', tag: t.label }),
          });
        }
      }
      for (const [idx, h] of activeNoteHeadings
        .filter((item) => !hq || item.text.toLowerCase().includes(hq) || item.noteTitle.toLowerCase().includes(hq))
        .slice(0, 16)
        .entries()) {
        out.push({
          id: `hdg-${h.noteId}-${idx}`,
          section: 'Headings',
          label: h.text,
          subtitle: `H${h.level} · ${h.noteTitle}`,
          icon: <Heading className="h-4 w-4 text-[var(--mote-accent)]" />,
          run: (split) => navigate({ kind: 'note', noteId: h.noteId, heading: h.text }, { split }),
        });
      }
      return out;
    }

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

    for (const c of workspace?.databases || []) {
      if (!c.deleted_at && !c.hidden_at && c.name.toLowerCase().includes(qLower)) {
        out.push({
          id: `col-${c.id}`,
          section: 'Collections',
          label: c.name,
          subtitle: 'Collection',
          icon: <Layers className="h-4 w-4 text-purple-500" />,
          run: (split) => navigate({ kind: 'collection', collectionId: c.id }, { split }),
        });
      }
    }

    for (const w of workspace?.whiteboards || []) {
      if (!w.deleted_at && !w.is_embedded && !w.hidden_at && w.title.toLowerCase().includes(qLower)) {
        out.push({
          id: `wb-${w.id}`,
          section: 'Canvases',
          label: w.title,
          subtitle: 'Canvas',
          icon: <Shapes className="h-4 w-4 text-amber-500" />,
          run: (split) => navigate({ kind: 'whiteboard', whiteboardId: w.id }, { split }),
        });
      }
    }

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

    for (const t of workspace?.tags || []) {
      if (t.label.toLowerCase().includes(qLower)) {
        out.push({
          id: `tag-${t.id}`,
          section: 'Tags',
          label: `#${t.label}`,
          subtitle: `${t.count} note${t.count === 1 ? '' : 's'}`,
          icon: <Hash className="h-4 w-4 text-[var(--mote-muted)]" />,
          run: () => navigate({ kind: 'home', tag: t.label }),
        });
      }
    }

    for (const cmd of commands) {
      if (cmd.label.toLowerCase().includes(qLower) || (cmd.subtitle || '').toLowerCase().includes(qLower)) {
        out.push(cmd);
      }
    }

    return out.slice(0, 24);
  }, [activeNoteHeadings, commands, hits, navigate, prefs.recent_note_ids, query, workspace]);

  const groupedSections = useMemo(() => {
    const groups: Array<{ section: PaletteSection; items: PaletteEntry[] }> = [];
    const byName = new Map<PaletteSection, PaletteEntry[]>();
    for (const entry of entries) {
      let arr = byName.get(entry.section);
      if (!arr) {
        arr = [];
        byName.set(entry.section, arr);
        groups.push({ section: entry.section, items: arr });
      }
      arr.push(entry);
    }
    return groups;
  }, [entries]);

  useEffect(() => {
    if (!commandPaletteOpen) return;
    if (entries.length === 0) {
      setSelectedValue('');
      return;
    }
    if (!entries.some((e) => e.id === selectedValue)) {
      setSelectedValue(entries[0].id);
    }
  }, [commandPaletteOpen, entries, selectedValue]);

  const { mounted, closing } = useAnimatedPresence(commandPaletteOpen, 170);

  if (!mounted) return null;

  const trimmedQuery = query.trim();
  const canQuickCreate = Boolean(trimmedQuery && !trimmedQuery.startsWith('>') && !trimmedQuery.startsWith('#'));

  return (
    /* 1:1 main: vertically centered, .mote-scrim (no full-viewport blur) */
    <div
      inert={closing || undefined}
      className={`mote-scrim fixed inset-0 z-[65] flex items-center justify-center p-4 ${
        closing ? 'mote-scrim-out' : 'mote-fade-in'
      }`}
      onClick={() => setCommandPaletteOpen(false)}
    >
      <Command
        shouldFilter={false}
        loop
        value={selectedValue}
        onValueChange={setSelectedValue}
        label="Command Palette"
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          splitModRef.current = e.metaKey || e.ctrlKey;
          if (e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            setCommandPaletteOpen(false);
          }
        }}
        className={`mote-glass-sheet w-[min(560px,92vw)] overflow-hidden rounded-[26px] p-4 ${
          closing ? 'mote-sheet-out' : 'mote-sheet-in'
        }`}
      >
        {/* 38px Search Input Header with smooth focus underline bloom & icon tint */}
        <div className="mote-focus-underline flex h-[38px] items-center gap-2.5 border-b border-[var(--mote-border)] px-1 pb-2">
          <Search className="h-[16px] w-[16px] shrink-0 text-[var(--mote-muted)]" />
          <Command.Input
            ref={inputRef}
            autoFocus
            value={query}
            onValueChange={setQuery}
            placeholder="Search notes, #tags, or > commands…"
            className="flex-1 bg-transparent text-[15px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
          />
          {query && (
            <button
              type="button"
              aria-label="Clear search"
              onClick={() => setQuery('')}
              className="mote-fade-in inline-flex h-6 w-6 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-black/[0.06] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.08] cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>

        {/* Fixed 340px Results List */}
        <Command.List className="mt-2 h-[340px] overflow-y-auto pr-0.5">
          <Command.Empty className="flex h-full flex-col items-center justify-center gap-3 text-center text-[12.5px] text-[var(--mote-muted)]">
            <p>
              {trimmedQuery.startsWith('#')
                ? 'No matching tags or headings found'
                : trimmedQuery
                  ? `No results for “${trimmedQuery}”`
                  : 'No matching items'}
            </p>
            {canQuickCreate && (
              <div className="flex flex-wrap items-center justify-center gap-2">
                <button
                  type="button"
                  onClick={() => {
                    void createAndOpenNote({ title: trimmedQuery });
                    setCommandPaletteOpen(false);
                  }}
                  className="mote-glass-pill inline-flex h-[32px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                >
                  <FilePlus className="h-3.5 w-3.5 text-blue-500 dark:text-blue-400" />
                  <span>New Note &ldquo;{trimmedQuery}&rdquo;</span>
                </button>
                <button
                  type="button"
                  onClick={() => {
                    void createAndOpenWhiteboard({ title: trimmedQuery });
                    setCommandPaletteOpen(false);
                  }}
                  className="mote-glass-pill inline-flex h-[32px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                >
                  <Shapes className="h-3.5 w-3.5 text-violet-500 dark:text-violet-400" />
                  <span>New Canvas &ldquo;{trimmedQuery}&rdquo;</span>
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    setCommandPaletteOpen(false);
                    try {
                      const created = await api.createFolder({ name: trimmedQuery });
                      await refreshWorkspace();
                      navigate({ kind: 'home', folderId: created.id });
                    } catch (err) {
                      pushToast({ kind: 'error', message: `Create folder failed: ${err instanceof Error ? err.message : String(err)}` });
                    }
                  }}
                  className="mote-glass-pill inline-flex h-[32px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                >
                  <FolderPlus className="h-3.5 w-3.5 text-amber-500 dark:text-amber-400" />
                  <span>New Folder &ldquo;{trimmedQuery}&rdquo;</span>
                </button>
                <button
                  type="button"
                  onClick={() => {
                    void createAndOpenCollection({ name: trimmedQuery });
                    setCommandPaletteOpen(false);
                  }}
                  className="mote-glass-pill inline-flex h-[32px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                >
                  <Layers className="h-3.5 w-3.5 text-emerald-500 dark:text-emerald-400" />
                  <span>New Collection &ldquo;{trimmedQuery}&rdquo;</span>
                </button>
              </div>
            )}
          </Command.Empty>

          {groupedSections.map((group) => (
            <Command.Group
              key={group.section}
              heading={group.section}
              className="mb-1.5 [&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-[11px] [&_[cmdk-group-heading]]:font-medium [&_[cmdk-group-heading]]:text-[var(--mote-muted)]"
            >
              {group.items.map((entry) => (
                <Command.Item
                  key={entry.id}
                  value={entry.id}
                  onMouseDown={(e) => {
                    splitModRef.current = e.metaKey || e.ctrlKey;
                  }}
                  onSelect={() => {
                    entry.run(splitModRef.current);
                    splitModRef.current = false;
                    setCommandPaletteOpen(false);
                  }}
                  className="flex w-full items-center gap-2.5 rounded-[12px] border-[0.75px] border-transparent px-2.5 py-2 text-left text-[var(--mote-fg)] transition-colors cursor-pointer data-[selected=true]:border-[var(--mote-accent)]/55 data-[selected=true]:bg-[var(--mote-accent)]/[0.08] hover:bg-black/[0.035] dark:hover:bg-white/[0.05]"
                >
                  <span className="shrink-0">{entry.icon}</span>
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-[13.5px] font-medium text-[var(--mote-fg)]">{entry.label}</div>
                    {entry.subtitle && (
                      <div className="truncate text-[11.5px] text-[var(--mote-muted)]">{entry.subtitle}</div>
                    )}
                  </div>
                  {entry.shortcut && (
                    <kbd className="shrink-0 rounded-[6px] bg-[var(--mote-wash-subtle)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--mote-muted)]">
                      {entry.shortcut}
                    </kbd>
                  )}
                </Command.Item>
              ))}
            </Command.Group>
          ))}
        </Command.List>

        {/* Footer: [↑][↓] Navigate · [↵] Open · [Esc] Close */}
        <div className="mt-2 flex items-center justify-between border-t border-[var(--mote-border)] pt-2.5 text-[11px] text-[var(--mote-muted)]">
          <div className="flex items-center gap-2.5">
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-[var(--mote-border)] px-1 font-mono text-[10px]">↑</kbd>
              <kbd className="rounded border border-[var(--mote-border)] px-1 font-mono text-[10px]">↓</kbd>
              <span>Navigate</span>
            </span>
            <span className="opacity-40">·</span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-[var(--mote-border)] px-1 font-mono text-[10px]">↵</kbd>
              <span>Open</span>
            </span>
            <span className="opacity-40">·</span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-[var(--mote-border)] px-1 font-mono text-[10px]">Esc</kbd>
              <span>Close</span>
            </span>
          </div>
          <span className="inline-flex items-center gap-1">
            <kbd className="rounded border border-[var(--mote-border)] px-1 font-mono text-[10px]">
              {modKey('CmdOrCtrl+↵')}
            </kbd>
            <span>Split</span>
          </span>
        </div>
      </Command>
    </div>
  );
}

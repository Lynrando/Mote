import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  ChevronDown,
  Folder,
  Hash,
  Home,
  Inbox,
  Layers,
  Pin,
  Plus,
  RotateCcw,
  Search,
  Star,
  X,
} from 'lucide-react';
import { MoteApiClient } from '../api/client';
import { useStandaloneTheme } from '../hooks/useStandaloneTheme';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID } from '../types/mote';
import type { Database, FolderInfo, TagInfo } from '../types/mote';
import { modKey, tagColorClass } from '../utils/format';

const DRAFT_STORAGE_KEY = 'mote:quicknote:draft:v1';
const DEFAULT_INBOX_DEST = `folder:${SYS_FOLDER_INBOX_ID}`;

interface QuickDraft {
  title: string;
  body: string;
  tags: string[];
  dest: string;
  favorite: boolean;
  pinOnSave: boolean;
}

function readDraft(): QuickDraft {
  try {
    const raw = localStorage.getItem(DRAFT_STORAGE_KEY);
    if (!raw) return { title: '', body: '', tags: [], dest: DEFAULT_INBOX_DEST, favorite: false, pinOnSave: false };
    const parsed = JSON.parse(raw) as Partial<QuickDraft & { tagsRaw?: string }>;
    const tags = Array.isArray(parsed.tags)
      ? parsed.tags.filter((t): t is string => typeof t === 'string' && t.trim().length > 0)
      : typeof parsed.tagsRaw === 'string'
        ? parsed.tagsRaw
            .split(/[\s,]+/)
            .map((t) => t.replace(/^#/, '').trim())
            .filter(Boolean)
        : [];
    return {
      title: parsed.title || '',
      body: parsed.body || '',
      tags,
      dest: parsed.dest !== undefined ? parsed.dest : DEFAULT_INBOX_DEST,
      favorite: Boolean(parsed.favorite),
      pinOnSave: Boolean(parsed.pinOnSave),
    };
  } catch {
    return { title: '', body: '', tags: [], dest: DEFAULT_INBOX_DEST, favorite: false, pinOnSave: false };
  }
}

export default function QuickNoteView() {
  const [api] = useState(() => new MoteApiClient());
  const [bootReady, setBootReady] = useState(false);
  const initial = useState(readDraft)[0];
  const [title, setTitle] = useState(initial.title);
  const [body, setBody] = useState(initial.body);
  const [tags, setTags] = useState<string[]>(initial.tags);
  const [tagInput, setTagInput] = useState('');
  const [addingTag, setAddingTag] = useState(false);
  const [tagMenuOpen, setTagMenuOpen] = useState(false);
  const [dest, setDest] = useState<string>(initial.dest); // "" | "folder:<id>" | "col:<id>"
  const [destOpen, setDestOpen] = useState(false);
  const [destQuery, setDestQuery] = useState('');
  const [destSel, setDestSel] = useState(0);
  const [favorite, setFavorite] = useState(initial.favorite);
  const [pinOnSave, setPinOnSave] = useState(initial.pinOnSave);
  const [folders, setFolders] = useState<FolderInfo[]>([]);
  const [collections, setCollections] = useState<Database[]>([]);
  const [workspaceTags, setWorkspaceTags] = useState<TagInfo[]>([]);
  const [status, setStatus] = useState<string>('');
  const [discardedDraft, setDiscardedDraft] = useState<QuickDraft | null>(null);
  const titleInputRef = useRef<HTMLInputElement | null>(null);
  const tagInputRef = useRef<HTMLInputElement | null>(null);
  const tagBoxRef = useRef<HTMLDivElement | null>(null);
  const destRef = useRef<HTMLDivElement | null>(null);

  useStandaloneTheme(api, bootReady);

  useEffect(() => {
    (async () => {
      if (window.moteDesktop) {
        const boot = await window.moteDesktop.getBootstrap();
        api.setBaseUrl(boot.apiBaseUrl);
        if (boot.apiToken) api.setToken(boot.apiToken);
      }
      setBootReady(true);
      const [ws, pol] = await Promise.all([
        api.getWorkspace().catch(() => null),
        api.getInboxPolicy().catch(() => null),
      ]);
      if (ws) {
        const allF = ws.folders.filter((f) => !f.deleted_at && !f.effective_hidden);
        const parentMap = new Map(allF.map((f) => [f.id, f.parent_id]));
        const inSkills = (id: string) => {
          let cur: string | null | undefined = id;
          let g = 0;
          while (cur && g++ < 32) {
            if (cur === SYS_FOLDER_SKILLS_ID) return true;
            cur = parentMap.get(cur) ?? null;
          }
          return false;
        };
        setFolders(allF.filter((f) => f.id !== SYS_FOLDER_INBOX_ID && !inSkills(f.id)));
        setCollections(ws.databases.filter((d) => !d.deleted_at && !d.hidden_at));
        setWorkspaceTags(ws.tags || []);
      }
      if (pol && !pol.quick_note_default && !initial.title && !initial.body) {
        setDest((prev) => (prev === DEFAULT_INBOX_DEST ? '' : prev));
      }
    })();
  }, [api]);

  // Persist draft so 15s idle window reclamation never loses unsaved thoughts
  useEffect(() => {
    try {
      if (!title && !body && tags.length === 0) {
        localStorage.removeItem(DRAFT_STORAGE_KEY);
      } else {
        localStorage.setItem(
          DRAFT_STORAGE_KEY,
          JSON.stringify({ title, body, tags, dest, favorite, pinOnSave }),
        );
      }
    } catch {
      // ignore storage quota errors
    }
  }, [body, dest, favorite, pinOnSave, tags, title]);

  // Close popovers on outside click
  useEffect(() => {
    if (!tagMenuOpen && !destOpen) return;
    const onDown = (e: MouseEvent) => {
      if (tagMenuOpen && tagBoxRef.current && !tagBoxRef.current.contains(e.target as Node)) {
        setTagMenuOpen(false);
        if (!tagInput.trim()) setAddingTag(false);
      }
      if (destOpen && destRef.current && !destRef.current.contains(e.target as Node)) {
        setDestOpen(false);
        setDestQuery('');
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [destOpen, tagInput, tagMenuOpen]);

  const addTag = useCallback((raw: string) => {
    const clean = raw.replace(/^#/, '').trim();
    if (!clean) return;
    setTags((prev) => (prev.includes(clean) ? prev : [...prev, clean]));
    setTagInput('');
  }, []);

  const removeTag = useCallback((label: string) => {
    setTags((prev) => prev.filter((t) => t !== label));
  }, []);

  const tagSuggestions = useMemo(() => {
    const q = tagInput.replace(/^#/, '').trim().toLowerCase();
    return workspaceTags
      .filter((t) => !tags.includes(t.label) && (!q || t.label.toLowerCase().includes(q)))
      .slice(0, 6);
  }, [tagInput, tags, workspaceTags]);

  const counts = useMemo(() => {
    const full = `${title}\n${body}`.trim();
    const chars = full.length;
    const words = full ? full.split(/\s+/).filter(Boolean).length : 0;
    return { chars, words };
  }, [body, title]);

  const destDisplay = useMemo(() => {
    if (dest === DEFAULT_INBOX_DEST) {
      return { kind: 'inbox' as const, label: 'Inbox' };
    }
    if (dest.startsWith('folder:')) {
      const id = dest.slice('folder:'.length);
      const found = folders.find((f) => f.id === id);
      return { kind: 'folder' as const, label: found?.name || 'Folder' };
    }
    if (dest.startsWith('col:')) {
      const id = dest.slice('col:'.length);
      const found = collections.find((c) => c.id === id);
      return { kind: 'collection' as const, label: found?.name || 'Collection' };
    }
    return { kind: 'root' as const, label: 'Workspace' };
  }, [collections, dest, folders]);

  const filteredFolders = useMemo(() => {
    const q = destQuery.trim().toLowerCase();
    return folders.filter((f) => !q || f.name.toLowerCase().includes(q));
  }, [destQuery, folders]);

  const filteredCols = useMemo(() => {
    const q = destQuery.trim().toLowerCase();
    return collections.filter((c) => !q || c.name.toLowerCase().includes(q));
  }, [collections, destQuery]);

  const destFlatOptions = useMemo(() => {
    const q = destQuery.trim().toLowerCase();
    const list: Array<{ value: string; label: string }> = [];
    if (!q || 'inbox'.includes(q)) list.push({ value: DEFAULT_INBOX_DEST, label: 'Inbox' });
    if (!q || 'workspace'.includes(q)) list.push({ value: '', label: 'Workspace' });
    for (const f of filteredFolders) list.push({ value: `folder:${f.id}`, label: f.name });
    for (const c of filteredCols) list.push({ value: `col:${c.id}`, label: c.name });
    return list;
  }, [destQuery, filteredCols, filteredFolders]);

  useEffect(() => {
    setDestSel(0);
  }, [destQuery, destOpen]);

  const save = useCallback(
    async (keepOpen = false) => {
      const trimmedBody = body.trim();
      const trimmedTitle = title.trim();
      const pendingTag = tagInput.replace(/^#/, '').trim();
      const finalTags = pendingTag && !tags.includes(pendingTag) ? [...tags, pendingTag] : tags;

      if (!trimmedBody && !trimmedTitle) {
        if (!keepOpen) void window.moteDesktop?.closeQuickNote();
        return;
      }
      setStatus('Saving…');
      try {
        const folderId = dest.startsWith('folder:') ? dest.slice('folder:'.length) : null;
        const databaseId = dest.startsWith('col:') ? dest.slice('col:'.length) : null;
        const created = await api.createNote({
          title: trimmedTitle || trimmedBody.split('\n')[0].slice(0, 60),
          markdown: trimmedBody,
          folder_id: folderId,
          database_id: databaseId,
          tags: finalTags,
          pinned: favorite,
        });
        if (pinOnSave && created?.id) {
          void window.moteDesktop?.pinNote(created.id);
        }
        setTitle('');
        setBody('');
        setTags([]);
        setTagInput('');
        setAddingTag(false);
        setFavorite(false);
        setPinOnSave(false);
        setDiscardedDraft(null);
        try {
          localStorage.removeItem(DRAFT_STORAGE_KEY);
        } catch {
          // ignore
        }
        if (keepOpen) {
          setStatus('Saved — ready for next note');
          setTimeout(() => setStatus(''), 1800);
          titleInputRef.current?.focus();
        } else {
          setStatus('');
          void window.moteDesktop?.closeQuickNote();
        }
      } catch (err) {
        setStatus(`Error: ${err instanceof Error ? err.message : String(err)}`);
      }
    },
    [api, body, dest, favorite, pinOnSave, tagInput, tags, title],
  );

  const handleDiscard = () => {
    if (!title && !body && tags.length === 0) return;
    setDiscardedDraft({ title, body, tags, dest, favorite, pinOnSave });
    setTitle('');
    setBody('');
    setTags([]);
    setTagInput('');
    setAddingTag(false);
    setFavorite(false);
    setPinOnSave(false);
    try {
      localStorage.removeItem(DRAFT_STORAGE_KEY);
    } catch {
      // ignore
    }
    titleInputRef.current?.focus();
  };

  const handleUndoDiscard = () => {
    if (!discardedDraft) return;
    setTitle(discardedDraft.title);
    setBody(discardedDraft.body);
    setTags(discardedDraft.tags);
    setDest(discardedDraft.dest);
    setFavorite(discardedDraft.favorite);
    setPinOnSave(discardedDraft.pinOnSave);
    setDiscardedDraft(null);
  };

  useEffect(() => {
    return window.moteDesktop?.onWindowCommand((cmd) => {
      if (cmd === 'save') void save(false);
    });
  }, [save]);

  const hasContent = Boolean(title.trim() || body.trim() || tags.length > 0);
  const isMac = typeof navigator !== 'undefined' && /mac/i.test(navigator.platform || navigator.userAgent);

  return (
    <div
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          if (destOpen) {
            e.preventDefault();
            setDestOpen(false);
            setDestQuery('');
            return;
          }
          if (tagMenuOpen || addingTag) {
            e.preventDefault();
            setTagMenuOpen(false);
            setAddingTag(false);
            return;
          }
          e.preventDefault();
          void window.moteDesktop?.closeQuickNote();
        } else if ((e.metaKey || e.ctrlKey) && e.shiftKey && e.key === 'Enter') {
          e.preventDefault();
          void save(true);
        } else if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) {
          e.preventDefault();
          void save(false);
        }
      }}
      className="mote-app-bg flex h-full flex-col overflow-hidden"
    >
      {/* 46px Top Drag Header (macOS traffic-light clearance + 26px Destination Pill + Circular Star/Pin) */}
      <header
        className={`mote-drag-region flex h-[46px] shrink-0 items-center justify-between gap-2 pr-3.5 ${
          isMac ? 'pl-[74px]' : 'pl-3.5'
        }`}
      >
        {/* 26px Searchable Destination Selector Pill */}
        <div ref={destRef} className="mote-no-drag relative">
          <button
            type="button"
            onClick={() => setDestOpen((v) => !v)}
            className="mote-glass-pill inline-flex h-[26px] max-w-[210px] items-center gap-1.5 rounded-full px-2.5 text-[12px] font-medium text-[var(--mote-fg)] hover:opacity-90 cursor-pointer"
          >
            {destDisplay.kind === 'inbox' ? (
              <Inbox className="h-3 w-3 shrink-0 text-[var(--mote-accent)]" />
            ) : destDisplay.kind === 'folder' ? (
              <Folder className="h-3 w-3 shrink-0 text-[var(--mote-accent)]" />
            ) : destDisplay.kind === 'collection' ? (
              <Layers className="h-3 w-3 shrink-0 text-purple-500" />
            ) : (
              <Home className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
            )}
            <span className="truncate">{destDisplay.label}</span>
            <ChevronDown className={`h-3 w-3 shrink-0 opacity-60 transition-transform ${destOpen ? 'rotate-180' : ''}`} />
          </button>

          <AnimatedOverlay
            open={destOpen}
            variant="pop-in"
            className="mote-glass-popover absolute top-full left-0 z-40 mt-1.5 w-[236px] overflow-hidden rounded-[16px] p-1.5 text-[12px]"
          >
              <div className="mote-field mb-1.5 flex items-center gap-1.5 px-2 py-1">
                <Search className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
                <input
                  autoFocus
                  value={destQuery}
                  onChange={(e) => setDestQuery(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'ArrowDown' && destFlatOptions.length > 0) {
                      e.preventDefault();
                      setDestSel((i) => (i + 1) % destFlatOptions.length);
                    } else if (e.key === 'ArrowUp' && destFlatOptions.length > 0) {
                      e.preventDefault();
                      setDestSel((i) => (i - 1 + destFlatOptions.length) % destFlatOptions.length);
                    } else if (e.key === 'Enter' && destFlatOptions[destSel]) {
                      e.preventDefault();
                      e.stopPropagation();
                      setDest(destFlatOptions[destSel].value);
                      setDestOpen(false);
                      setDestQuery('');
                    }
                  }}
                  placeholder="Filter destination…"
                  className="min-w-0 flex-1 bg-transparent text-[11.5px] outline-none"
                />
              </div>
              <div className="max-h-[210px] overflow-y-auto space-y-0.5">
                {(!destQuery.trim() || 'inbox'.includes(destQuery.trim().toLowerCase())) && (
                  <button
                    type="button"
                    onMouseEnter={() => setDestSel(destFlatOptions.findIndex((o) => o.value === DEFAULT_INBOX_DEST))}
                    onClick={() => {
                      setDest(DEFAULT_INBOX_DEST);
                      setDestOpen(false);
                      setDestQuery('');
                    }}
                    className={`flex w-full items-center justify-between rounded-[9px] px-2 py-1.5 text-left cursor-pointer ${
                      destFlatOptions[destSel]?.value === DEFAULT_INBOX_DEST
                        ? 'bg-[var(--mote-accent-soft)]'
                        : 'hover:bg-black/[0.05] dark:hover:bg-white/[0.08]'
                    }`}
                  >
                    <span className="inline-flex items-center gap-2">
                      <Inbox className="h-3.5 w-3.5 text-[var(--mote-accent)]" />
                      <span className="font-medium">Inbox</span>
                    </span>
                    {dest === DEFAULT_INBOX_DEST && <Check className="h-3.5 w-3.5 text-[var(--mote-accent)]" />}
                  </button>
                )}
                {(!destQuery.trim() || 'workspace'.includes(destQuery.trim().toLowerCase())) && (
                  <button
                    type="button"
                    onMouseEnter={() => setDestSel(destFlatOptions.findIndex((o) => o.value === ''))}
                    onClick={() => {
                      setDest('');
                      setDestOpen(false);
                      setDestQuery('');
                    }}
                    className={`flex w-full items-center justify-between rounded-[9px] px-2 py-1.5 text-left cursor-pointer ${
                      destFlatOptions[destSel]?.value === ''
                        ? 'bg-[var(--mote-accent-soft)]'
                        : 'hover:bg-black/[0.05] dark:hover:bg-white/[0.08]'
                    }`}
                  >
                    <span className="inline-flex items-center gap-2">
                      <Home className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                      <span>Workspace</span>
                    </span>
                    {dest === '' && <Check className="h-3.5 w-3.5 text-[var(--mote-accent)]" />}
                  </button>
                )}

                {filteredFolders.length > 0 && (
                  <>
                    <div className="px-2 pt-1.5 pb-0.5 text-[10.5px] font-medium text-[var(--mote-muted)]">Folders</div>
                    {filteredFolders.map((f) => {
                      const val = `folder:${f.id}`;
                      return (
                        <button
                          key={f.id}
                          type="button"
                          onMouseEnter={() => setDestSel(destFlatOptions.findIndex((o) => o.value === val))}
                          onClick={() => {
                            setDest(val);
                            setDestOpen(false);
                            setDestQuery('');
                          }}
                          className={`flex w-full items-center justify-between rounded-[9px] px-2 py-1.5 text-left cursor-pointer ${
                            destFlatOptions[destSel]?.value === val
                              ? 'bg-[var(--mote-accent-soft)]'
                              : 'hover:bg-black/[0.05] dark:hover:bg-white/[0.08]'
                          }`}
                        >
                          <span className="inline-flex min-w-0 items-center gap-2">
                            <Folder className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
                            <span className="truncate">{f.name}</span>
                          </span>
                          {dest === val && <Check className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />}
                        </button>
                      );
                    })}
                  </>
                )}

                {filteredCols.length > 0 && (
                  <>
                    <div className="px-2 pt-1.5 pb-0.5 text-[10.5px] font-medium text-[var(--mote-muted)]">Collections</div>
                    {filteredCols.map((c) => {
                      const val = `col:${c.id}`;
                      return (
                        <button
                          key={c.id}
                          type="button"
                          onMouseEnter={() => setDestSel(destFlatOptions.findIndex((o) => o.value === val))}
                          onClick={() => {
                            setDest(val);
                            setDestOpen(false);
                            setDestQuery('');
                          }}
                          className={`flex w-full items-center justify-between rounded-[9px] px-2 py-1.5 text-left cursor-pointer ${
                            destFlatOptions[destSel]?.value === val
                              ? 'bg-[var(--mote-accent-soft)]'
                              : 'hover:bg-black/[0.05] dark:hover:bg-white/[0.08]'
                          }`}
                        >
                          <span className="inline-flex min-w-0 items-center gap-2">
                            <Layers className="h-3.5 w-3.5 shrink-0 text-purple-500" />
                            <span className="truncate">{c.name}</span>
                          </span>
                          {dest === val && <Check className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />}
                        </button>
                      );
                    })}
                  </>
                )}
                {destFlatOptions.length === 0 && (
                  <div className="px-2 py-4 text-center text-[11.5px] text-[var(--mote-muted)]">
                    No matching destinations
                  </div>
                )}
              </div>
          </AnimatedOverlay>
        </div>

        {/* Circular 26×26 Star & Pin buttons */}
        <div className="mote-no-drag flex items-center gap-1.5">
          <button
            type="button"
            title={favorite ? 'Unmark favorite' : 'Mark as favorite'}
            onClick={() => setFavorite((v) => !v)}
            className={`mote-glass-pill inline-flex h-[26px] w-[26px] items-center justify-center rounded-full transition-colors cursor-pointer ${
              favorite ? 'text-amber-500' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Star
              key={favorite ? 'fav' : 'unfav'}
              className={`h-[13px] w-[13px] ${favorite ? 'mote-icon-pop fill-amber-400' : ''}`}
            />
          </button>
          <button
            type="button"
            title={pinOnSave ? 'Will open pinned on save' : 'Pin floating window after saving'}
            onClick={() => setPinOnSave((v) => !v)}
            className={`mote-glass-pill inline-flex h-[26px] w-[26px] items-center justify-center rounded-full transition-colors cursor-pointer ${
              pinOnSave ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Pin className="h-[13px] w-[13px]" />
          </button>
        </div>
      </header>

      {/* Frameless Writing Area */}
      <div className="flex min-h-0 flex-1 flex-col px-5 pt-2 pb-3">
        {discardedDraft && (
          <div className="mote-glass-pill mote-pop-in mb-2.5 flex items-center justify-between rounded-full px-3.5 py-1.5 text-xs">
            <span className="text-[var(--mote-muted)]">Draft discarded</span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={handleUndoDiscard}
                className="inline-flex items-center gap-1 font-medium text-[var(--mote-accent)] hover:underline cursor-pointer"
              >
                <RotateCcw className="h-3 w-3" /> Undo
              </button>
              <button
                type="button"
                onClick={() => setDiscardedDraft(null)}
                className="text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <X className="h-3 w-3" />
              </button>
            </div>
          </div>
        )}

        {/* Frameless 22px Bold "Untitled" Title with quiet accent focus underline */}
        <div className="mote-focus-underline mb-2 pb-0.5">
          <input
            ref={titleInputRef}
            autoFocus
            value={title}
            onChange={(e) => {
              setTitle(e.target.value);
              if (discardedDraft) setDiscardedDraft(null);
            }}
            placeholder="Untitled"
            className="w-full bg-transparent text-[22px] font-bold tracking-[-0.02em] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/45"
          />
        </div>

        {/* Borderless Writing Canvas */}
        <textarea
          value={body}
          onChange={(e) => {
            setBody(e.target.value);
            if (discardedDraft) setDiscardedDraft(null);
          }}
          placeholder="Capture an idea, checklist, or Markdown snippet…"
          className="min-h-0 flex-1 resize-none border-0 bg-transparent text-[14.5px] leading-[1.58] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/55"
        />

        {/* Borderless Inline Chromatic Tag Bar — collapses to quiet `+ Tag` pill */}
        <div ref={tagBoxRef} className="relative mt-2 flex flex-wrap items-center gap-1.5">
          {tags.map((t) => (
            <span
              key={t}
              className={`inline-flex h-[24px] items-center gap-1 rounded-full px-2.5 text-[11.5px] font-medium ${tagColorClass(t)}`}
            >
              <span>#{t}</span>
              <button
                type="button"
                aria-label={`Remove tag ${t}`}
                onClick={() => removeTag(t)}
                className="opacity-70 hover:opacity-100 cursor-pointer"
              >
                <X className="h-2.5 w-2.5" />
              </button>
            </span>
          ))}

          {addingTag ? (
            <div className="mote-field-pill inline-flex h-[24px] items-center gap-1 px-2.5 text-[11.5px]">
              <Hash className="h-3 w-3 text-[var(--mote-muted)]" />
              <input
                ref={tagInputRef}
                autoFocus
                value={tagInput}
                onFocus={() => setTagMenuOpen(true)}
                onChange={(e) => {
                  setTagInput(e.target.value);
                  setTagMenuOpen(true);
                }}
                onKeyDown={(e) => {
                  if ((e.key === 'Enter' || e.key === ',' || e.key === 'Tab') && tagInput.trim()) {
                    e.preventDefault();
                    addTag(tagInput);
                  } else if (e.key === 'Enter' && !tagInput.trim()) {
                    e.preventDefault();
                    setAddingTag(false);
                    setTagMenuOpen(false);
                  } else if (e.key === 'Backspace' && !tagInput && tags.length > 0) {
                    removeTag(tags[tags.length - 1]);
                  }
                }}
                placeholder="Tag name…"
                className="w-[92px] bg-transparent text-[11.5px] outline-none"
              />
            </div>
          ) : (
            <button
              type="button"
              onClick={() => {
                setAddingTag(true);
                setTagMenuOpen(true);
                setTimeout(() => tagInputRef.current?.focus(), 0);
              }}
              className="inline-flex h-[24px] items-center gap-1 rounded-full border border-[var(--mote-border)] px-2.5 text-[11.5px] text-[var(--mote-muted)] hover:border-[var(--mote-border-strong)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Plus className="h-3 w-3" />
              <span>Tag</span>
            </button>
          )}

          {addingTag && tagMenuOpen && tagSuggestions.length > 0 && (
            <div className="mote-glass-popover mote-pop-up absolute bottom-full left-0 z-30 mb-1.5 max-h-40 w-52 overflow-y-auto rounded-[14px] p-1">
              {tagSuggestions.map((t) => (
                <button
                  key={t.id}
                  type="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    addTag(t.label);
                  }}
                  className="flex w-full items-center justify-between rounded-[9px] px-2.5 py-1 text-left text-xs hover:bg-black/[0.05] dark:hover:bg-white/[0.08] cursor-pointer"
                >
                  <span>#{t.label}</span>
                  <span className="text-[10.5px] tabular-nums text-[var(--mote-muted)]">{t.count}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      </div>

      {/* Dedicated 44px Frosted Footer */}
      <footer className="flex h-[44px] shrink-0 items-center justify-between gap-2 border-t border-[var(--mote-border)] bg-[var(--mote-surface-solid)]/55 px-4 text-[12px] backdrop-blur-md">
        <div className="flex min-w-0 items-center gap-2.5 text-[11.5px] text-[var(--mote-muted)]">
          <span className={`truncate tabular-nums ${status.startsWith('Error:') ? 'font-medium text-[var(--mote-danger)]' : ''}`}>
            {status || `${counts.words} ${counts.words === 1 ? 'word' : 'words'} · ${counts.chars} ${counts.chars === 1 ? 'char' : 'chars'}`}
          </span>
          {hasContent && (
            <button
              type="button"
              onClick={handleDiscard}
              className="rounded-full px-2 py-0.5 text-[11.5px] text-[var(--mote-muted)] hover:bg-red-500/10 hover:text-red-500 cursor-pointer"
            >
              Discard
            </button>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            title={`Save and start another (${modKey('CmdOrCtrl+Shift+↵')})`}
            onClick={() => void save(true)}
            className="mote-glass-pill h-[28px] rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
          >
            Save &amp; New
          </button>
          <button
            type="button"
            onClick={() => void save(false)}
            className={`mote-glass-accent inline-flex h-[28px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium transition-opacity cursor-pointer ${
              hasContent ? 'opacity-100' : 'opacity-50'
            }`}
          >
            <span>Save</span>
            <span className="text-[10.5px] opacity-80">{modKey('CmdOrCtrl+↵')}</span>
          </button>
        </div>
      </footer>
    </div>
  );
}

import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Folder, Hash, Pin, Plus, RotateCcw, Send, Star, Trash2, X } from 'lucide-react';
import { MoteApiClient } from '../api/client';
import { useStandaloneTheme } from '../hooks/useStandaloneTheme';
import type { Database, FolderInfo, TagInfo } from '../types/mote';
import { modKey } from '../utils/format';

const DRAFT_STORAGE_KEY = 'mote:quicknote:draft:v1';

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
    if (!raw) return { title: '', body: '', tags: [], dest: '', favorite: false, pinOnSave: false };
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
      dest: parsed.dest || '',
      favorite: Boolean(parsed.favorite),
      pinOnSave: Boolean(parsed.pinOnSave),
    };
  } catch {
    return { title: '', body: '', tags: [], dest: '', favorite: false, pinOnSave: false };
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
  const [tagMenuOpen, setTagMenuOpen] = useState(false);
  const [dest, setDest] = useState<string>(initial.dest); // "" | "folder:<id>" | "col:<id>"
  const [favorite, setFavorite] = useState(initial.favorite);
  const [pinOnSave, setPinOnSave] = useState(initial.pinOnSave);
  const [folders, setFolders] = useState<FolderInfo[]>([]);
  const [collections, setCollections] = useState<Database[]>([]);
  const [workspaceTags, setWorkspaceTags] = useState<TagInfo[]>([]);
  const [status, setStatus] = useState<string>('');
  const [discardedDraft, setDiscardedDraft] = useState<QuickDraft | null>(null);
  const titleInputRef = useRef<HTMLInputElement | null>(null);
  const tagBoxRef = useRef<HTMLDivElement | null>(null);

  useStandaloneTheme(api, bootReady);

  useEffect(() => {
    (async () => {
      if (window.moteDesktop) {
        const boot = await window.moteDesktop.getBootstrap();
        api.setBaseUrl(boot.apiBaseUrl);
        if (boot.apiToken) api.setToken(boot.apiToken);
      }
      setBootReady(true);
      const ws = await api.getWorkspace().catch(() => null);
      if (ws) {
        setFolders(ws.folders.filter((f) => !f.deleted_at && !f.effective_hidden));
        setCollections(ws.databases.filter((d) => !d.deleted_at && !d.hidden_at));
        setWorkspaceTags(ws.tags || []);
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

  // Close tag autocomplete popover on outside click
  useEffect(() => {
    if (!tagMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (tagBoxRef.current && !tagBoxRef.current.contains(e.target as Node)) {
        setTagMenuOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [tagMenuOpen]);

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

  return (
    <div
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          if (tagMenuOpen) {
            e.preventDefault();
            setTagMenuOpen(false);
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
      className="mote-app-bg flex h-full flex-col p-4"
    >
      {/* Top Drag Header */}
      <div className="mote-drag-region mb-2 flex items-center justify-between gap-2 text-xs text-[var(--mote-muted)]">
        <div className="flex items-center gap-2">
          <span className="font-semibold text-[var(--mote-fg)]">Quick Note</span>
          {counts.chars > 0 && (
            <span className="text-[11px]">
              {counts.words}w · {counts.chars}c
            </span>
          )}
        </div>
        <div className="mote-no-drag flex items-center gap-1">
          <button
            type="button"
            title={favorite ? 'Unmark favorite' : 'Mark as favorite'}
            onClick={() => setFavorite((v) => !v)}
            className={`rounded-md p-1 transition-colors cursor-pointer ${
              favorite
                ? 'bg-amber-500/15 text-amber-500'
                : 'text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)]'
            }`}
          >
            <Star className={`h-3.5 w-3.5 ${favorite ? 'fill-amber-400' : ''}`} />
          </button>
          <button
            type="button"
            title={pinOnSave ? 'Will open pinned on save' : 'Pin floating window after saving'}
            onClick={() => setPinOnSave((v) => !v)}
            className={`rounded-md p-1 transition-colors cursor-pointer ${
              pinOnSave
                ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                : 'text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)]'
            }`}
          >
            <Pin className="h-3.5 w-3.5" />
          </button>
          {hasContent && (
            <button
              type="button"
              title="Discard draft"
              onClick={handleDiscard}
              className="rounded-md p-1 text-[var(--mote-muted)] hover:bg-red-500/12 hover:text-red-500 cursor-pointer"
            >
              <Trash2 className="h-3.5 w-3.5" />
            </button>
          )}
          <span className="ml-1 text-[11px]">{status || `${modKey('CmdOrCtrl+↵')} save`}</span>
        </div>
      </div>

      {/* Undo Discard Banner */}
      {discardedDraft && (
        <div className="mb-2 flex items-center justify-between rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-3 py-1.5 text-xs">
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

      <input
        ref={titleInputRef}
        autoFocus
        value={title}
        onChange={(e) => {
          setTitle(e.target.value);
          if (discardedDraft) setDiscardedDraft(null);
        }}
        placeholder="Title (optional)"
        className="mb-2 bg-transparent text-base font-semibold outline-none placeholder:text-[var(--mote-muted)]/50"
      />

      <textarea
        value={body}
        onChange={(e) => {
          setBody(e.target.value);
          if (discardedDraft) setDiscardedDraft(null);
        }}
        placeholder="Capture an idea, checklist, or Markdown snippet…"
        className="min-h-0 flex-1 resize-none rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] p-3 text-sm leading-relaxed outline-none focus:border-[var(--mote-accent)]"
      />

      {/* Interactive Tag Chips + Autocomplete */}
      <div ref={tagBoxRef} className="relative mt-2">
        <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2 py-1 text-xs">
          <Hash className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
          {tags.map((t) => (
            <span
              key={t}
              className="inline-flex items-center gap-1 rounded-full bg-[var(--mote-accent-soft)] px-2 py-0.5 text-[11px] font-medium text-[var(--mote-accent)]"
            >
              #{t}
              <button
                type="button"
                onClick={() => removeTag(t)}
                className="hover:opacity-70 cursor-pointer"
              >
                <X className="h-2.5 w-2.5" />
              </button>
            </span>
          ))}
          <input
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
              } else if (e.key === 'Backspace' && !tagInput && tags.length > 0) {
                removeTag(tags[tags.length - 1]);
              }
            }}
            placeholder={tags.length ? 'Add tag…' : 'Add #tags…'}
            className="min-w-[80px] flex-1 bg-transparent outline-none"
          />
        </div>

        {tagMenuOpen && tagSuggestions.length > 0 && (
          <div className="mote-glass absolute bottom-full left-0 z-30 mb-1 max-h-40 w-60 overflow-y-auto rounded-xl p-1 shadow-xl">
            {tagSuggestions.map((t) => (
              <button
                key={t.id}
                type="button"
                onMouseDown={(e) => {
                  e.preventDefault();
                  addTag(t.label);
                }}
                className="flex w-full items-center justify-between rounded-lg px-2.5 py-1 text-left text-xs hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-accent)] cursor-pointer"
              >
                <span>#{t.label}</span>
                <span className="text-[10px] text-[var(--mote-muted)]">{t.count}</span>
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Bottom Destination & Action Bar */}
      <div className="mt-2 flex items-center justify-between gap-2 text-xs">
        <div className="flex min-w-0 flex-1 items-center gap-1 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2 py-1">
          <Folder className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
          <select
            value={dest}
            onChange={(e) => setDest(e.target.value)}
            className="w-full truncate bg-transparent outline-none cursor-pointer"
          >
            <option value="">Workspace Root</option>
            {folders.length > 0 && (
              <optgroup label="Folders">
                {folders.map((f) => (
                  <option key={f.id} value={`folder:${f.id}`}>
                    {f.name}
                  </option>
                ))}
              </optgroup>
            )}
            {collections.length > 0 && (
              <optgroup label="Collections">
                {collections.map((c) => (
                  <option key={c.id} value={`col:${c.id}`}>
                    {c.name}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            title={`Save and start another (${modKey('CmdOrCtrl+Shift+↵')})`}
            onClick={() => void save(true)}
            className="inline-flex items-center gap-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-1.5 font-medium hover:border-[var(--mote-accent)] cursor-pointer"
          >
            <Plus className="h-3.5 w-3.5" />
            Save &amp; New
          </button>
          <button
            type="button"
            onClick={() => void save(false)}
            className="inline-flex items-center gap-1 rounded-xl bg-[var(--mote-accent)] px-3.5 py-1.5 font-medium text-white cursor-pointer"
          >
            <Send className="h-3.5 w-3.5" />
            Save
          </button>
        </div>
      </div>
    </div>
  );
}

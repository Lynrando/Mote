import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { JSONContent } from '@tiptap/react';
import {
  Check,
  ChevronDown,
  Folder,
  Hash,
  Home,
  Inbox,
  Layers,
  ListTodo,
  Paperclip,
  Pin,
  Plus,
  RotateCcw,
  Search,
  Star,
  Type,
  X,
} from 'lucide-react';
import { MoteApiClient } from '../api/client';
import { useStandaloneTheme } from '../hooks/useStandaloneTheme';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import {
  EMPTY_RICH_DOC,
  InboxRichEditor,
  extractInlineHashtagsFromDoc,
  isRichDocEmpty,
  markdownToFallbackDoc,
  type InboxRichEditorHandle,
} from './inbox/InboxRichEditor';
import { SYS_FOLDER_INBOX_ID } from '../types/mote';
import type { Database, FolderInfo, NoteSummary, TagInfo } from '../types/mote';
import { modKey, tagColorClass } from '../utils/format';
import { computeSkillSubtreeIds } from '../utils/workspaceSelectors';

const DRAFT_STORAGE_KEY = 'mote:quicknote:draft:v1';
const DEFAULT_INBOX_DEST = `folder:${SYS_FOLDER_INBOX_ID}`;

interface QuickDraft {
  title: string;
  body: string;
  docJson?: JSONContent;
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
      docJson: parsed.docJson && typeof parsed.docJson === 'object' ? parsed.docJson : undefined,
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
  const initialDoc = useMemo(
    () => initial.docJson ?? (initial.body ? markdownToFallbackDoc(initial.body) : EMPTY_RICH_DOC),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  const [title, setTitle] = useState(initial.title);
  const [titleOpen, setTitleOpen] = useState(() => Boolean(initial.title));
  const [docJson, setDocJson] = useState<JSONContent>(initialDoc);
  const [docRev, setDocRev] = useState(0);
  const [hasBody, setHasBody] = useState(() => !isRichDocEmpty(initialDoc));
  const [plainText, setPlainText] = useState(initial.body);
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
  const [dragActive, setDragActive] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [folders, setFolders] = useState<FolderInfo[]>([]);
  const [collections, setCollections] = useState<Database[]>([]);
  const [workspaceNotes, setWorkspaceNotes] = useState<NoteSummary[]>([]);
  const [workspaceTags, setWorkspaceTags] = useState<TagInfo[]>([]);
  const [status, setStatus] = useState<string>('');
  const [discardedDraft, setDiscardedDraft] = useState<QuickDraft | null>(null);

  const composerRef = useRef<InboxRichEditorHandle | null>(null);
  const titleInputRef = useRef<HTMLInputElement | null>(null);
  const tagInputRef = useRef<HTMLInputElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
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
        const skillSubtree = computeSkillSubtreeIds(allF);
        setFolders(allF.filter((f) => f.id !== SYS_FOLDER_INBOX_ID && !skillSubtree.has(f.id)));
        setCollections(ws.databases.filter((d) => !d.deleted_at && !d.hidden_at));
        setWorkspaceNotes(ws.notes || []);
        setWorkspaceTags(ws.tags || []);
      }
      if (pol && !pol.quick_note_default && !initial.title && !initial.body && isRichDocEmpty(initialDoc)) {
        setDest((prev) => (prev === DEFAULT_INBOX_DEST ? '' : prev));
      }
    })();
  }, [api, initial.body, initial.title, initialDoc]);

  // Persist rich draft so 15s idle window reclamation never loses unsaved thoughts or formatting
  useEffect(() => {
    try {
      if (!title && !hasBody && tags.length === 0) {
        localStorage.removeItem(DRAFT_STORAGE_KEY);
      } else {
        localStorage.setItem(
          DRAFT_STORAGE_KEY,
          JSON.stringify({ title, body: plainText, docJson: hasBody ? docJson : undefined, tags, dest, favorite, pinOnSave }),
        );
      }
    } catch {
      // ignore storage quota errors
    }
  }, [dest, docJson, favorite, hasBody, pinOnSave, plainText, tags, title]);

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
    const full = `${title}\n${plainText}`.trim();
    const chars = full.length;
    const words = full ? full.split(/\s+/).filter(Boolean).length : 0;
    return { chars, words };
  }, [plainText, title]);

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

  const toggleTitle = () => {
    if (titleOpen || title) {
      if (!title.trim()) {
        setTitleOpen(false);
        composerRef.current?.focus();
      } else {
        titleInputRef.current?.focus();
      }
      return;
    }
    setTitleOpen(true);
    window.requestAnimationFrame(() => titleInputRef.current?.focus());
  };

  const uploadAttachments = async (files: File[]) => {
    if (!files.length) return;
    setUploading(true);
    try {
      await composerRef.current?.insertFiles(files);
    } finally {
      setUploading(false);
    }
  };

  const save = useCallback(
    async (keepOpen = false) => {
      const currentDoc = composerRef.current?.getJSON() ?? docJson;
      const bodyEmpty = composerRef.current?.isEmpty() ?? !hasBody;
      const trimmedTitle = title.trim();
      const pendingTag = tagInput.replace(/^#/, '').trim();
      const inlineTags = extractInlineHashtagsFromDoc(currentDoc);
      const tagSet = new Set<string>(tags);
      if (pendingTag) tagSet.add(pendingTag);
      for (const t of inlineTags) tagSet.add(t);
      const finalTags = Array.from(tagSet);

      if (bodyEmpty && !trimmedTitle) {
        if (!keepOpen) void window.moteDesktop?.closeQuickNote();
        return;
      }
      setStatus('Saving…');
      try {
        let mdContent = (composerRef.current?.getPlainText() ?? plainText).trim();
        if (!bodyEmpty && typeof api.stringifyMarkdown === 'function') {
          try {
            const res = await api.stringifyMarkdown(currentDoc);
            if (typeof res?.markdown === 'string') mdContent = res.markdown.trim();
          } catch {
            // Fall back to plain text while preserving lossless content_json
          }
        }

        let createdId: string | undefined;
        if (dest === DEFAULT_INBOX_DEST && !pinOnSave) {
          const created = await api.captureInbox({
            title: trimmedTitle || undefined,
            content_json: !bodyEmpty ? currentDoc : undefined,
            content: mdContent || trimmedTitle,
            tags: finalTags,
            pinned: favorite,
          });
          createdId = created?.id;
        } else {
          const folderId = dest.startsWith('folder:') ? dest.slice('folder:'.length) : null;
          const databaseId = dest.startsWith('col:') ? dest.slice('col:'.length) : null;
          const derivedTitle = trimmedTitle || (mdContent.split('\n')[0] || 'Untitled').slice(0, 60);
          const created = await api.createNote({
            title: derivedTitle,
            markdown: mdContent,
            content_json: !bodyEmpty ? currentDoc : undefined,
            folder_id: folderId,
            database_id: databaseId,
            tags: finalTags,
            pinned: favorite,
          });
          createdId = created?.id;
        }
        if (pinOnSave && createdId) {
          void window.moteDesktop?.pinNote(createdId);
        }

        setTitle('');
        setTitleOpen(false);
        setDocJson(EMPTY_RICH_DOC);
        setHasBody(false);
        setPlainText('');
        composerRef.current?.clear();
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
          composerRef.current?.focus();
        } else {
          setStatus('');
          void window.moteDesktop?.closeQuickNote();
        }
      } catch (err) {
        setStatus(`Error: ${err instanceof Error ? err.message : String(err)}`);
      }
    },
    [api, dest, docJson, favorite, hasBody, pinOnSave, plainText, tagInput, tags, title],
  );

  const handleDiscard = () => {
    if (!title && !hasBody && tags.length === 0) return;
    const currentDoc = composerRef.current?.getJSON() ?? docJson;
    const currentPlain = composerRef.current?.getPlainText() ?? plainText;
    setDiscardedDraft({ title, body: currentPlain, docJson: currentDoc, tags, dest, favorite, pinOnSave });
    setTitle('');
    setTitleOpen(false);
    setDocJson(EMPTY_RICH_DOC);
    setHasBody(false);
    setPlainText('');
    composerRef.current?.clear();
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
    composerRef.current?.focus();
  };

  const handleUndoDiscard = () => {
    if (!discardedDraft) return;
    const restoredDoc = discardedDraft.docJson ?? markdownToFallbackDoc(discardedDraft.body);
    setTitle(discardedDraft.title);
    setTitleOpen(Boolean(discardedDraft.title));
    setDocJson(restoredDoc);
    setDocRev((r) => r + 1);
    setHasBody(!isRichDocEmpty(restoredDoc));
    setPlainText(discardedDraft.body);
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

  const hasContent = Boolean(title.trim() || hasBody || tags.length > 0);
  const isMac = typeof navigator !== 'undefined' && /mac/i.test(navigator.platform || navigator.userAgent);

  return (
    <div
      onDragOver={(e) => {
        if (Array.from(e.dataTransfer.types || []).includes('Files')) {
          e.preventDefault();
          setDragActive(true);
        }
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragActive(false);
      }}
      onDrop={(e) => {
        setDragActive(false);
        const files = Array.from(e.dataTransfer.files || []);
        if (files.length > 0) {
          e.preventDefault();
          void uploadAttachments(files);
        }
      }}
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
          if (e.defaultPrevented) return;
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
      className={`mote-app-bg flex h-full flex-col overflow-hidden ${dragActive ? 'ring-2 ring-inset ring-[var(--mote-accent)]' : ''}`}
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
            className="mote-glass-popover absolute top-full left-0 z-40 mt-1.5 w-[240px] rounded-[18px] p-2 text-[12px]"
          >
            <div className="mote-field-pill mb-2 flex h-[28px] items-center gap-1.5 px-2.5">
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
                className="h-full min-w-0 flex-1 bg-transparent p-0 text-[11.5px] leading-none outline-none"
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

      {/* Frameless Rich Writing Area (1:1 Inbox Composer muscle memory) */}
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

        {/* Calm Collapsible Title (hidden at rest, toggled via Title pill — 1:1 InboxView) */}
        {(titleOpen || Boolean(title)) && (
          <div className="mote-fade-in mb-2 flex items-center gap-2 border-b border-[var(--mote-border)]/55 pb-2">
            <input
              ref={titleInputRef}
              data-testid="quicknote-title-input"
              value={title}
              onChange={(e) => {
                setTitle(e.target.value);
                if (discardedDraft) setDiscardedDraft(null);
              }}
              onKeyDown={(e) => {
                if ((e.key === 'Enter' && !e.shiftKey) || e.key === 'ArrowDown') {
                  e.preventDefault();
                  composerRef.current?.focus();
                } else if (e.key === 'Backspace' && !title) {
                  e.preventDefault();
                  setTitleOpen(false);
                  composerRef.current?.focus();
                } else if (e.key === 'Escape') {
                  e.preventDefault();
                  e.stopPropagation();
                  e.currentTarget.blur();
                  if (!title.trim()) setTitleOpen(false);
                }
              }}
              placeholder="Title"
              className="min-w-0 flex-1 bg-transparent text-[16px] font-semibold tracking-[-0.01em] text-[var(--mote-fg)] outline-none placeholder:font-medium placeholder:text-[var(--mote-placeholder)]"
            />
            <button
              type="button"
              title={title ? 'Clear title' : 'Hide title'}
              aria-label={title ? 'Clear title' : 'Hide title'}
              onClick={() => {
                setTitle('');
                setTitleOpen(false);
                composerRef.current?.focus();
              }}
              className="inline-flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)]/75 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-3 w-3" />
            </button>
          </div>
        )}

        {/* Document-Grade Rich Writing Canvas */}
        <div className="min-h-0 flex-1 overflow-y-auto pr-0.5">
          <InboxRichEditor
            ref={composerRef}
            testId="quicknote-composer"
            initialContent={docJson}
            contentRevision={docRev}
            autoFocus
            apiClient={api}
            workspaceNotes={workspaceNotes}
            onErrorToast={(msg) => setStatus(`Error: ${msg}`)}
            placeholder="Write a thought, type / for blocks, [[ to link, or @ for dates…"
            onChange={(nextDoc, empty) => {
              setDocJson(nextDoc);
              setHasBody(!empty);
              setPlainText(composerRef.current?.getPlainText() || '');
              if (discardedDraft) setDiscardedDraft(null);
            }}
            onSubmit={() => void save(false)}
            onEscape={() => void window.moteDesktop?.closeQuickNote()}
            onBackspaceAtStart={() => {
              if (!titleOpen && !title) return false;
              titleInputRef.current?.focus();
              const len = titleInputRef.current?.value.length ?? 0;
              titleInputRef.current?.setSelectionRange(len, len);
              return true;
            }}
          />
        </div>

        {/* Unified Compact Action & Chromatic Tag Strip */}
        <div ref={tagBoxRef} className="relative mt-2 flex flex-wrap items-center gap-1.5 border-t border-[var(--mote-border)]/50 pt-2">
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => {
              const files = Array.from(e.target.files || []);
              if (files.length) void uploadAttachments(files);
              e.target.value = '';
            }}
          />

          <button
            type="button"
            data-testid="quicknote-title-toggle"
            title={titleOpen || title ? 'Edit or hide title' : 'Add a title'}
            onClick={toggleTitle}
            className={`inline-flex h-[24px] items-center gap-1 rounded-full px-2 text-[11.5px] font-medium transition-colors cursor-pointer ${
              titleOpen || title
                ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Type className="h-3 w-3" />
            <span>Title</span>
          </button>

          <button
            type="button"
            title="Insert block (/)"
            onClick={() => composerRef.current?.openSlashMenu()}
            className="inline-flex h-[24px] items-center gap-1 rounded-full px-2 text-[11.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <span className="font-mono text-[11px] font-semibold">/</span>
            <span>Block</span>
          </button>

          <button
            type="button"
            title="Insert checklist"
            onClick={() => composerRef.current?.insertChecklist()}
            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ListTodo className="h-3.5 w-3.5" />
          </button>

          <button
            type="button"
            disabled={uploading}
            title="Attach image or file"
            onClick={() => fileInputRef.current?.click()}
            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] disabled:opacity-45 cursor-pointer"
          >
            <Paperclip className="h-3.5 w-3.5" />
          </button>

          <span className="mx-0.5 h-3.5 w-px bg-[var(--mote-border)]" />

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
            <div className="relative z-40">
              <div className="mote-field-pill mote-pop-in inline-flex h-[24px] items-center gap-1 px-2.5 text-[11.5px]">
                <Hash className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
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
                  className="h-full w-[96px] bg-transparent p-0 text-[11.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
                />
              </div>
              {tagMenuOpen && tagSuggestions.length > 0 && (
                <div className="mote-glass-popover mote-pop-up absolute right-0 bottom-full z-40 mb-1.5 max-h-[184px] w-48 overflow-y-auto rounded-[14px] p-1">
                  {tagSuggestions.map((t) => (
                    <button
                      key={t.id}
                      type="button"
                      onMouseDown={(e) => {
                        e.preventDefault();
                        addTag(t.label);
                      }}
                      className="flex h-[28px] w-full items-center justify-between gap-2 rounded-[9px] px-2 text-left text-[12px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                    >
                      <span className="flex min-w-0 items-center gap-1">
                        <Hash className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
                        <span className="truncate">{t.label}</span>
                      </span>
                      <span className="shrink-0 rounded-full bg-[var(--mote-wash)] px-1.5 py-[1px] text-[10px] tabular-nums text-[var(--mote-muted)]">
                        {t.count}
                      </span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          ) : (
            <button
              type="button"
              onClick={() => {
                setAddingTag(true);
                setTagMenuOpen(true);
                setTimeout(() => tagInputRef.current?.focus(), 0);
              }}
              className="inline-flex h-[24px] items-center gap-1 rounded-full px-2 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <Plus className="h-3 w-3" />
              <span>Tag</span>
            </button>
          )}
        </div>
      </div>

      {/* Floating Liquid Glass Footer Capsule */}
      <footer className="mote-glass-pill mx-3.5 mb-3 flex h-[40px] shrink-0 items-center justify-between gap-2 rounded-full pr-1.5 pl-4 text-[12px]">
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
            className="mote-glass-btn h-[28px] rounded-full px-3 text-[12px] font-medium cursor-pointer"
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

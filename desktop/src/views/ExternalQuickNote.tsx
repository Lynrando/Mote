import React, { useCallback, useEffect, useState } from 'react';
import { Folder, Hash, Send } from 'lucide-react';
import { MoteApiClient } from '../api/client';
import { useStandaloneTheme } from '../hooks/useStandaloneTheme';
import type { Database, FolderInfo } from '../types/mote';
import { modKey } from '../utils/format';

const DRAFT_STORAGE_KEY = 'mote:quicknote:draft:v1';

function readDraft(): { title: string; body: string; tagsRaw: string; dest: string } {
  try {
    const raw = localStorage.getItem(DRAFT_STORAGE_KEY);
    if (!raw) return { title: '', body: '', tagsRaw: '', dest: '' };
    const parsed = JSON.parse(raw) as Partial<{ title: string; body: string; tagsRaw: string; dest: string }>;
    return {
      title: parsed.title || '',
      body: parsed.body || '',
      tagsRaw: parsed.tagsRaw || '',
      dest: parsed.dest || '',
    };
  } catch {
    return { title: '', body: '', tagsRaw: '', dest: '' };
  }
}

export default function QuickNoteView() {
  const [api] = useState(() => new MoteApiClient());
  const [bootReady, setBootReady] = useState(false);
  const initial = useState(readDraft)[0];
  const [title, setTitle] = useState(initial.title);
  const [body, setBody] = useState(initial.body);
  const [tagsRaw, setTagsRaw] = useState(initial.tagsRaw);
  const [dest, setDest] = useState<string>(initial.dest); // "" | "folder:<id>" | "col:<id>"
  const [folders, setFolders] = useState<FolderInfo[]>([]);
  const [collections, setCollections] = useState<Database[]>([]);
  const [status, setStatus] = useState<string>('');

  useStandaloneTheme(api, bootReady);

  useEffect(() => {
    (async () => {
      if (window.moteDesktop) {
        const boot = await window.moteDesktop.getBootstrap();
        api.setBaseUrl(boot.apiBaseUrl);
      }
      setBootReady(true);
      const ws = await api.getWorkspace().catch(() => null);
      if (ws) {
        setFolders(ws.folders.filter((f) => !f.deleted_at && !f.effective_hidden));
        setCollections(ws.databases.filter((d) => !d.deleted_at && !d.hidden_at));
      }
    })();
  }, [api]);

  // Persist draft so 15s idle window reclamation never loses unsaved thoughts
  useEffect(() => {
    try {
      if (!title && !body && !tagsRaw) {
        localStorage.removeItem(DRAFT_STORAGE_KEY);
      } else {
        localStorage.setItem(DRAFT_STORAGE_KEY, JSON.stringify({ title, body, tagsRaw, dest }));
      }
    } catch {
      // ignore storage quota errors
    }
  }, [body, dest, tagsRaw, title]);

  const save = useCallback(async () => {
    const trimmedBody = body.trim();
    const trimmedTitle = title.trim();
    if (!trimmedBody && !trimmedTitle) {
      void window.moteDesktop?.closeQuickNote();
      return;
    }
    setStatus('Saving…');
    try {
      const tags = tagsRaw
        .split(/[\s,]+/)
        .map((t) => t.replace(/^#/, '').trim())
        .filter(Boolean);
      const folderId = dest.startsWith('folder:') ? dest.slice('folder:'.length) : null;
      const databaseId = dest.startsWith('col:') ? dest.slice('col:'.length) : null;
      await api.createNote({
        title: trimmedTitle || trimmedBody.split('\n')[0].slice(0, 60),
        markdown: trimmedBody,
        folder_id: folderId,
        database_id: databaseId,
        tags,
      });
      setTitle('');
      setBody('');
      setTagsRaw('');
      setStatus('');
      try {
        localStorage.removeItem(DRAFT_STORAGE_KEY);
      } catch {
        // ignore
      }
      void window.moteDesktop?.closeQuickNote();
    } catch (err) {
      setStatus(`Error: ${err instanceof Error ? err.message : String(err)}`);
    }
  }, [api, body, dest, tagsRaw, title]);

  useEffect(() => {
    return window.moteDesktop?.onWindowCommand((cmd) => {
      if (cmd === 'save') void save();
    });
  }, [save]);

  return (
    <div
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          e.preventDefault();
          void window.moteDesktop?.closeQuickNote();
        } else if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) {
          e.preventDefault();
          void save();
        }
      }}
      className="mote-app-bg flex h-full flex-col p-4"
    >
      <div className="mote-drag-region mb-2 flex items-center justify-between text-xs text-[var(--mote-muted)]">
        <span className="font-semibold text-[var(--mote-fg)]">Quick Note</span>
        <span>{status || `${modKey('CmdOrCtrl+↵')} to save · Esc to close`}</span>
      </div>

      <input
        autoFocus
        value={title}
        onChange={(e) => setTitle(e.target.value)}
        placeholder="Title (optional)"
        className="mb-2 bg-transparent text-base font-semibold outline-none placeholder:text-[var(--mote-muted)]/50"
      />

      <textarea
        value={body}
        onChange={(e) => setBody(e.target.value)}
        placeholder="Capture an idea, #tag, or Markdown snippet…"
        className="min-h-0 flex-1 resize-none rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] p-3 text-sm leading-relaxed outline-none focus:border-[var(--mote-accent)]"
      />

      <div className="mt-2.5 flex items-center justify-between gap-2 text-xs">
        <div className="flex flex-1 items-center gap-2">
          <div className="flex items-center gap-1 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2 py-1">
            <Folder className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            <select
              value={dest}
              onChange={(e) => setDest(e.target.value)}
              className="bg-transparent outline-none cursor-pointer"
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
          <div className="flex flex-1 items-center gap-1 rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] px-2 py-1">
            <Hash className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            <input
              value={tagsRaw}
              onChange={(e) => setTagsRaw(e.target.value)}
              placeholder="tags…"
              className="w-full bg-transparent outline-none"
            />
          </div>
        </div>

        <button
          type="button"
          onClick={() => void save()}
          className="inline-flex items-center gap-1 rounded-xl bg-[var(--mote-accent)] px-3.5 py-1.5 font-medium text-white cursor-pointer"
        >
          <Send className="h-3.5 w-3.5" />
          Save
        </button>
      </div>
    </div>
  );
}

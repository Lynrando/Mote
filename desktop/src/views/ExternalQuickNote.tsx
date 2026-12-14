import React, { useEffect, useState } from 'react';
import { Folder, Hash, Send } from 'lucide-react';
import { MoteApiClient } from '../api/client';
import type { FolderInfo } from '../types/mote';

export default function QuickNoteView() {
  const [api] = useState(() => new MoteApiClient());
  const [title, setTitle] = useState('');
  const [body, setBody] = useState('');
  const [tagsRaw, setTagsRaw] = useState('');
  const [folderId, setFolderId] = useState<string>('');
  const [folders, setFolders] = useState<FolderInfo[]>([]);
  const [status, setStatus] = useState<string>('');

  useEffect(() => {
    (async () => {
      if (window.moteDesktop) {
        const boot = await window.moteDesktop.getBootstrap();
        api.setBaseUrl(boot.apiBaseUrl);
      }
      const ws = await api.getWorkspace().catch(() => null);
      if (ws) {
        setFolders(ws.folders.filter((f) => !f.deleted_at && !f.effective_hidden));
      }
    })();
  }, [api]);

  const save = async () => {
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
      await api.createNote({
        title: trimmedTitle || trimmedBody.split('\n')[0].slice(0, 60),
        markdown: trimmedBody,
        folder_id: folderId || null,
        tags,
      });
      setTitle('');
      setBody('');
      setTagsRaw('');
      setStatus('');
      void window.moteDesktop?.closeQuickNote();
    } catch (err) {
      setStatus(`Error: ${err instanceof Error ? err.message : String(err)}`);
    }
  };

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
        <span>{status || '⌘↵ to save · Esc to close'}</span>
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
              value={folderId}
              onChange={(e) => setFolderId(e.target.value)}
              className="bg-transparent outline-none cursor-pointer"
            >
              <option value="">Workspace Root</option>
              {folders.map((f) => (
                <option key={f.id} value={f.id}>
                  {f.name}
                </option>
              ))}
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

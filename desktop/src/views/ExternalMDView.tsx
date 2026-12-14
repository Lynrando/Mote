import React, { useCallback, useEffect, useRef, useState } from 'react';
import { EditorContent, useEditor } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import Underline from '@tiptap/extension-underline';
import Link from '@tiptap/extension-link';
import Highlight from '@tiptap/extension-highlight';
import TaskList from '@tiptap/extension-task-list';
import TaskItem from '@tiptap/extension-task-item';
import { Table, TableRow, TableCell, TableHeader } from '@tiptap/extension-table';
import { FolderInput, RefreshCw, Save } from 'lucide-react';
import { MoteApiClient } from '../api/client';
import { useStandaloneTheme } from '../hooks/useStandaloneTheme';
import { IS_MAC } from '../utils/format';

function splitYamlFrontmatter(raw: string): { frontmatter: string; body: string } {
  const m = /^(---\r?\n[\s\S]*?\r?\n---\r?\n?)/.exec(raw);
  if (!m) return { frontmatter: '', body: raw };
  return { frontmatter: m[1], body: raw.slice(m[1].length) };
}

export default function ExternalMDView({ filePath }: { filePath: string }) {
  const [api] = useState(() => new MoteApiClient());
  const [bootReady, setBootReady] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [diskChanged, setDiskChanged] = useState(false);
  const [confirmOverwrite, setConfirmOverwrite] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [status, setStatus] = useState('Loading…');
  const [hasFrontmatter, setHasFrontmatter] = useState(false);
  const frontmatterRef = useRef('');
  const lastMtimeRef = useRef(0);

  useStandaloneTheme(api, bootReady);

  useEffect(() => {
    void window.moteDesktop?.setDocumentEdited(dirty);
  }, [dirty]);

  const editor = useEditor({
    extensions: [
      StarterKit,
      Underline,
      Highlight.configure({ multicolor: true }),
      Link.configure({ openOnClick: false, autolink: true }),
      TaskList,
      TaskItem.configure({ nested: true }),
      Table,
      TableRow,
      TableHeader,
      TableCell,
    ],
    editorProps: { attributes: { class: 'mote-prose' } },
    onUpdate: () => setDirty(true),
  });

  const loadFromDisk = useCallback(async () => {
    if (!window.moteDesktop) return;
    setErrorMsg(null);
    try {
      const boot = await window.moteDesktop.getBootstrap();
      api.setBaseUrl(boot.apiBaseUrl);
      setBootReady(true);
      const { content, mtimeMs } = await window.moteDesktop.readExternalFile(filePath);
      lastMtimeRef.current = mtimeMs;
      const { frontmatter, body } = splitYamlFrontmatter(content);
      frontmatterRef.current = frontmatter;
      setHasFrontmatter(Boolean(frontmatter));
      const parsed = await api.parseMarkdown(body);
      editor?.commands.setContent(parsed.content_json, { emitUpdate: false });
      setDirty(false);
      setDiskChanged(false);
      setConfirmOverwrite(false);
      setStatus('Synced with disk');
    } catch (err) {
      setStatus('Load error');
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  }, [api, editor, filePath]);

  useEffect(() => {
    if (editor) void loadFromDisk();
  }, [editor, loadFromDisk]);

  useEffect(() => {
    const off = window.moteDesktop?.onExternalFileChanged(({ filePath: changed, mtimeMs }) => {
      if (changed !== filePath || Math.abs(mtimeMs - lastMtimeRef.current) < 250) return;
      if (!dirty) {
        void loadFromDisk();
      } else {
        setDiskChanged(true);
      }
    });
    return () => off?.();
  }, [dirty, filePath, loadFromDisk]);

  const saveToDisk = useCallback(
    async (forceOverwrite = false) => {
      if (!editor || !window.moteDesktop) return;
      if (diskChanged && !forceOverwrite) {
        setConfirmOverwrite(true);
        return;
      }
      setErrorMsg(null);
      setStatus('Saving…');
      try {
        const { markdown } = await api.stringifyMarkdown(editor.getJSON());
        const fullContent = frontmatterRef.current ? `${frontmatterRef.current}${markdown}` : markdown;
        const { mtimeMs } = await window.moteDesktop.writeExternalFile(filePath, fullContent);
        lastMtimeRef.current = mtimeMs;
        setDirty(false);
        setDiskChanged(false);
        setConfirmOverwrite(false);
        setStatus('Saved to disk');
      } catch (err) {
        setStatus('Save error');
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    },
    [api, diskChanged, editor, filePath],
  );

  const saveToMote = async () => {
    if (!editor) return;
    setErrorMsg(null);
    try {
      const baseName = filePath.split(/[/\\]/).pop()?.replace(/\.[^.]+$/, '') || 'Imported Note';
      await api.createNote({ title: baseName, content_json: editor.getJSON() });
      setStatus('Copied into Mote Vault');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void saveToDisk();
      }
    };
    window.addEventListener('keydown', onKey);
    const offCmd = window.moteDesktop?.onWindowCommand((cmd) => {
      if (cmd === 'save') void saveToDisk();
    });
    return () => {
      window.removeEventListener('keydown', onKey);
      offCmd?.();
    };
  }, [saveToDisk]);

  const filename = filePath.split(/[/\\]/).pop() || filePath;

  return (
    <div className="mote-app-bg flex h-full flex-col">
      <header
        className={`mote-chrome mote-drag-region flex h-12 items-center justify-between border-b border-[var(--mote-border)] pr-4 text-xs ${
          IS_MAC ? 'pl-20' : 'pl-4'
        }`}
      >
        <div className="flex items-center gap-2 truncate">
          <span className="font-semibold">{filename}</span>
          {hasFrontmatter && (
            <span className="rounded bg-zinc-500/15 px-1.5 py-0.5 font-mono text-[10px] text-[var(--mote-muted)]">YAML</span>
          )}
          <span className="text-[var(--mote-muted)]">{dirty ? '• Unsaved' : status}</span>
        </div>
        <div className="mote-no-drag flex items-center gap-1.5">
          <button
            type="button"
            onClick={() => void loadFromDisk()}
            className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 cursor-pointer"
          >
            <RefreshCw className="h-3.5 w-3.5" /> Reload
          </button>
          <button
            type="button"
            onClick={() => void saveToMote()}
            className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 cursor-pointer"
          >
            <FolderInput className="h-3.5 w-3.5" /> Save to Mote
          </button>
          <button
            type="button"
            onClick={() => void saveToDisk()}
            className={`inline-flex items-center gap-1 rounded-lg px-3 py-1 font-medium cursor-pointer ${
              dirty
                ? 'bg-[var(--mote-accent)] text-white'
                : 'border border-[var(--mote-border)] text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Save className="h-3.5 w-3.5" /> Save
          </button>
        </div>
      </header>

      {errorMsg && (
        <div className="flex items-center justify-between border-b border-red-500/35 bg-red-500/12 px-5 py-2 text-xs text-red-600 dark:text-red-400">
          <span>{errorMsg}</span>
          <button type="button" onClick={() => setErrorMsg(null)} className="underline cursor-pointer">
            Dismiss
          </button>
        </div>
      )}

      {confirmOverwrite && (
        <div className="flex items-center justify-between border-b border-red-500/35 bg-red-500/12 px-5 py-2 text-xs">
          <span>This file changed externally on disk. Overwrite disk copy with your edits?</span>
          <div className="flex gap-2">
            <button
              type="button"
              autoFocus
              onClick={() => setConfirmOverwrite(false)}
              className="rounded-md border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2.5 py-0.5 cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={() => void saveToDisk(true)}
              className="rounded-md bg-red-600 px-2.5 py-0.5 font-medium text-white cursor-pointer"
            >
              Overwrite Disk
            </button>
          </div>
        </div>
      )}

      {diskChanged && !confirmOverwrite && (
        <div className="flex items-center justify-between border-b border-amber-500/30 bg-amber-500/12 px-5 py-2 text-xs">
          <span>This file changed on disk outside Mote.</span>
          <div className="flex gap-2">
            <button type="button" onClick={() => setDiskChanged(false)} className="rounded-md border border-[var(--mote-border)] px-2 py-0.5 cursor-pointer">
              Keep Mine
            </button>
            <button type="button" onClick={() => void loadFromDisk()} className="rounded-md bg-amber-600 px-2.5 py-0.5 font-medium text-white cursor-pointer">
              Reload from Disk
            </button>
          </div>
        </div>
      )}

      <div className="flex-1 overflow-y-auto px-8 py-6">
        <div className="mx-auto max-w-3xl">
          <EditorContent editor={editor} />
        </div>
      </div>
    </div>
  );
}

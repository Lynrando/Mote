import React, { useCallback, useEffect, useRef, useState } from 'react';
import { EditorContent, useEditor } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import TaskList from '@tiptap/extension-task-list';
import TaskItem from '@tiptap/extension-task-item';
import { Table, TableRow, TableCell, TableHeader } from '@tiptap/extension-table';
import { FolderInput, RefreshCw, Save } from 'lucide-react';
import { MoteApiClient } from '../api/client';

export default function ExternalMDView({ filePath }: { filePath: string }) {
  const [api] = useState(() => new MoteApiClient());
  const [dirty, setDirty] = useState(false);
  const [diskChanged, setDiskChanged] = useState(false);
  const [status, setStatus] = useState('Loaded');
  const lastMtimeRef = useRef(0);

  const editor = useEditor({
    extensions: [
      StarterKit,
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
    const boot = await window.moteDesktop.getBootstrap();
    api.setBaseUrl(boot.apiBaseUrl);
    const { content, mtimeMs } = await window.moteDesktop.readExternalFile(filePath);
    lastMtimeRef.current = mtimeMs;
    const parsed = await api.parseMarkdown(content);
    editor?.commands.setContent(parsed.content_json, { emitUpdate: false });
    setDirty(false);
    setDiskChanged(false);
    setStatus('Synced with disk');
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

  const saveToDisk = useCallback(async () => {
    if (!editor || !window.moteDesktop) return;
    setStatus('Saving…');
    const { markdown } = await api.stringifyMarkdown(editor.getJSON());
    const { mtimeMs } = await window.moteDesktop.writeExternalFile(filePath, markdown);
    lastMtimeRef.current = mtimeMs;
    setDirty(false);
    setDiskChanged(false);
    setStatus('Saved to disk');
  }, [api, editor, filePath]);

  const saveToMote = async () => {
    if (!editor) return;
    const baseName = filePath.split(/[/\\]/).pop()?.replace(/\.[^.]+$/, '') || 'Imported Note';
    await api.createNote({ title: baseName, content_json: editor.getJSON() });
    setStatus('Copied into Mote Vault');
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void saveToDisk();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [saveToDisk]);

  const filename = filePath.split(/[/\\]/).pop() || filePath;

  return (
    <div className="mote-app-bg flex h-full flex-col">
      <header className="mote-chrome mote-drag-region flex h-12 items-center justify-between border-b border-[var(--mote-border)] pl-20 pr-4 text-xs">
        <div className="flex items-center gap-2 truncate">
          <span className="font-semibold">{filename}</span>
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
            className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent)] px-3 py-1 font-medium text-white cursor-pointer"
          >
            <Save className="h-3.5 w-3.5" /> Save
          </button>
        </div>
      </header>

      {diskChanged && (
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

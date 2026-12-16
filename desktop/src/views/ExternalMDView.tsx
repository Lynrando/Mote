import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { EditorContent, useEditor } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import Underline from '@tiptap/extension-underline';
import Link from '@tiptap/extension-link';
import Highlight from '@tiptap/extension-highlight';
import TaskList from '@tiptap/extension-task-list';
import TaskItem from '@tiptap/extension-task-item';
import { Table, TableRow, TableCell, TableHeader } from '@tiptap/extension-table';
import { FolderInput, RefreshCw, Save, Search } from 'lucide-react';
import { MoteApiClient } from '../api/client';
import { useStandaloneTheme } from '../hooks/useStandaloneTheme';
import { MoteCodeBlockExtension } from '../editor/extensions/codeBlock';
import { BlockMathExtension, InlineMathExtension } from '../editor/extensions/math';
import {
  CalloutExtension,
  ColumnExtension,
  ColumnListExtension,
  ToggleBlockContent,
  ToggleBlockExtension,
  ToggleBlockSummary,
  ToggleHeadingContent,
  ToggleHeadingExtension,
  ToggleHeadingSummary,
} from '../editor/extensions/richNodes';
import {
  FindReplaceExtension,
  getFindState,
  jumpToFindMatch,
  replaceAllMatches,
  replaceCurrentMatch,
  updateFindState,
  type FindOptions,
} from '../editor/extensions/findReplace';
import { FindReplaceBar } from '../editor/EditorPopovers';
import { buildSlashCommands, SlashCommandPopup, type SlashCommandItem } from '../editor/SlashMenu';
import { TableAndColumnControls } from '../editor/TableAndColumnControls';
import { IS_MAC, modKey } from '../utils/format';

function splitYamlFrontmatter(raw: string): { frontmatter: string; body: string } {
  const m = /^(---\r?\n[\s\S]*?\r?\n---\r?\n?)/.exec(raw);
  if (!m) return { frontmatter: '', body: raw };
  return { frontmatter: m[1], body: raw.slice(m[1].length) };
}

const VAULT_ONLY_SLASH_IDS = new Set(['html', 'image', 'file', 'canvas', 'collection', 'embed']);

export default function ExternalMDView({ filePath }: { filePath: string }) {
  const [api] = useState(() => new MoteApiClient());
  const [bootReady, setBootReady] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [diskChanged, setDiskChanged] = useState(false);
  const [confirmOverwrite, setConfirmOverwrite] = useState(false);
  const [confirmDiscardReload, setConfirmDiscardReload] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [status, setStatus] = useState('Loading…');
  const [hasFrontmatter, setHasFrontmatter] = useState(false);
  const frontmatterRef = useRef('');
  const lastMtimeRef = useRef(0);

  // Slash command popup state
  const [slashState, setSlashState] = useState<{
    query: string;
    from: number;
    to: number;
    position: { top: number; left: number };
  } | null>(null);

  // Find & Replace bar state
  const [findOpen, setFindOpen] = useState(false);
  const [showReplace, setShowReplace] = useState(false);
  const [replaceQuery, setReplaceQuery] = useState('');
  const [findOptions, setFindOptions] = useState<FindOptions>({
    query: '',
    caseSensitive: false,
    wholeWord: false,
    useRegex: false,
    activeIndex: 0,
  });
  const [findMatchCount, setFindMatchCount] = useState(0);
  const [findRegexError, setFindRegexError] = useState<string | null>(null);

  useStandaloneTheme(api, bootReady);

  useEffect(() => {
    void window.moteDesktop?.setDocumentEdited(dirty);
  }, [dirty]);

  const slashItems = useMemo(
    () => buildSlashCommands({}).filter((item) => !VAULT_ONLY_SLASH_IDS.has(item.id)),
    [],
  );

  const editor = useEditor({
    extensions: [
      StarterKit.configure({ codeBlock: false }),
      MoteCodeBlockExtension,
      InlineMathExtension,
      BlockMathExtension,
      CalloutExtension,
      ToggleHeadingSummary,
      ToggleHeadingContent,
      ToggleHeadingExtension,
      ToggleBlockSummary,
      ToggleBlockContent,
      ToggleBlockExtension,
      ColumnExtension,
      ColumnListExtension,
      FindReplaceExtension,
      Underline,
      Highlight.configure({ multicolor: true }),
      Link.configure({ openOnClick: false, autolink: true }),
      TaskList,
      TaskItem.configure({ nested: true }),
      Table.configure({ resizable: true }),
      TableRow,
      TableHeader,
      TableCell,
    ],
    editorProps: { attributes: { class: 'mote-prose' } },
    onUpdate: ({ editor: ed }) => {
      setDirty(true);
      const st = getFindState(ed);
      if (st) {
        setFindMatchCount(st.matches.length);
        setFindRegexError(st.regexError);
      }
      // Detect `/` slash command at cursor
      const { selection } = ed.state;
      if (!selection.empty) {
        setSlashState(null);
        return;
      }
      const $from = selection.$from;
      const textBefore = $from.parent.textBetween(0, $from.parentOffset, undefined, '\ufffc');
      const m = /(?:^|\s)\/([^\s/]*)$/.exec(textBefore);
      if (m && $from.parent.type.name !== 'codeBlock') {
        const slashLen = m[1].length + 1;
        const from = selection.from - slashLen;
        const coords = ed.view.coordsAtPos(selection.from);
        setSlashState({
          query: m[1],
          from,
          to: selection.from,
          position: { top: coords.bottom + 6, left: coords.left },
        });
      } else {
        setSlashState(null);
      }
    },
    onSelectionUpdate: ({ editor: ed }) => {
      if (ed.state.selection.empty) return;
      setSlashState(null);
    },
  });

  const applyFindPatch = useCallback(
    (patch: Partial<FindOptions>) => {
      setFindOptions((prev) => {
        const next = { ...prev, ...patch };
        if (editor) {
          const st = updateFindState(editor, next);
          if (st) {
            setFindMatchCount(st.matches.length);
            setFindRegexError(st.regexError);
            next.activeIndex = st.options.activeIndex;
          }
        }
        return next;
      });
    },
    [editor],
  );

  const closeFind = useCallback(() => {
    setFindOpen(false);
    setShowReplace(false);
    if (editor) {
      updateFindState(editor, { query: '', activeIndex: 0 });
    }
    setFindOptions((prev) => ({ ...prev, query: '', activeIndex: 0 }));
    setFindMatchCount(0);
    setFindRegexError(null);
  }, [editor]);

  const loadFromDisk = useCallback(async () => {
    if (!window.moteDesktop) return;
    setErrorMsg(null);
    try {
      const boot = await window.moteDesktop.getBootstrap();
      api.setBaseUrl(boot.apiBaseUrl);
      if (boot.apiToken) api.setToken(boot.apiToken);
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
      setConfirmDiscardReload(false);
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

  const requestReloadFromDisk = useCallback(() => {
    if (dirty) {
      setConfirmDiscardReload(true);
      return;
    }
    void loadFromDisk();
  }, [dirty, loadFromDisk]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (confirmOverwrite) {
          e.preventDefault();
          setConfirmOverwrite(false);
          return;
        }
        if (confirmDiscardReload) {
          e.preventDefault();
          setConfirmDiscardReload(false);
          return;
        }
      }
      const mod = e.metaKey || e.ctrlKey;
      if (mod && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void saveToDisk();
      } else if (mod && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        setFindOpen(true);
        if (e.altKey) setShowReplace(true);
        const selected = editor && !editor.state.selection.empty
          ? editor.state.doc.textBetween(editor.state.selection.from, editor.state.selection.to, ' ')
          : '';
        if (selected && selected.length <= 80 && !selected.includes('\n')) {
          applyFindPatch({ query: selected, activeIndex: 0 });
        }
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
  }, [applyFindPatch, confirmDiscardReload, confirmOverwrite, editor, saveToDisk]);

  const handleSelectSlash = useCallback(
    (item: SlashCommandItem) => {
      if (!editor || !slashState) return;
      editor.chain().focus().deleteRange({ from: slashState.from, to: slashState.to }).run();
      setSlashState(null);
      item.run(editor);
    },
    [editor, slashState],
  );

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
            title={`Find in file (${modKey('CmdOrCtrl+F')})`}
            onClick={() => setFindOpen((v) => !v)}
            className={`mote-pressable inline-flex h-[28px] w-[28px] items-center justify-center rounded-full transition-colors cursor-pointer ${
              findOpen
                ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Search className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={requestReloadFromDisk}
            className="mote-glass-pill mote-pressable inline-flex h-[28px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
          >
            <RefreshCw className="h-3.5 w-3.5" /> Reload
          </button>
          <button
            type="button"
            onClick={() => void saveToMote()}
            className="mote-glass-pill mote-pressable inline-flex h-[28px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
          >
            <FolderInput className="h-3.5 w-3.5" /> Save to Mote
          </button>
          <button
            type="button"
            title={`Save to disk (${modKey('CmdOrCtrl+S')})`}
            onClick={() => void saveToDisk()}
            className={`mote-pressable inline-flex h-[28px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium cursor-pointer ${
              dirty
                ? 'mote-glass-accent hover:opacity-92'
                : 'mote-glass-pill text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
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
              className="mote-glass-pill rounded-full px-3 py-1 font-medium text-[var(--mote-fg)] cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={() => void saveToDisk(true)}
              className="rounded-full bg-red-600 px-3 py-1 font-medium text-white cursor-pointer"
            >
              Overwrite Disk
            </button>
          </div>
        </div>
      )}

      {confirmDiscardReload && (
        <div className="flex items-center justify-between border-b border-red-500/35 bg-red-500/12 px-5 py-2 text-xs">
          <span>Discard your unsaved edits and reload this file from disk?</span>
          <div className="flex gap-2">
            <button
              type="button"
              autoFocus
              onClick={() => setConfirmDiscardReload(false)}
              className="mote-glass-pill rounded-full px-3 py-1 font-medium text-[var(--mote-fg)] cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={() => void loadFromDisk()}
              className="rounded-full bg-red-600 px-3 py-1 font-medium text-white cursor-pointer"
            >
              Discard &amp; Reload
            </button>
          </div>
        </div>
      )}

      {diskChanged && !confirmOverwrite && !confirmDiscardReload && (
        <div className="flex items-center justify-between border-b border-amber-500/30 bg-amber-500/12 px-5 py-2 text-xs">
          <span>This file changed on disk outside Mote.</span>
          <div className="flex gap-2">
            <button
              type="button"
              onClick={() => setDiskChanged(false)}
              className="rounded-md border border-[var(--mote-border)] px-2 py-0.5 cursor-pointer"
            >
              Keep Mine
            </button>
            <button
              type="button"
              onClick={requestReloadFromDisk}
              className="rounded-md bg-amber-600 px-2.5 py-0.5 font-medium text-white cursor-pointer"
            >
              Reload from Disk
            </button>
          </div>
        </div>
      )}

      <div data-mote-scroll="primary" className="flex-1 overflow-y-auto px-8 py-6">
        <div className="mx-auto max-w-3xl">
          {findOpen && (
            <FindReplaceBar
              options={findOptions}
              matchCount={findMatchCount}
              regexError={findRegexError}
              showReplace={showReplace}
              replaceQuery={replaceQuery}
              onChangeOptions={applyFindPatch}
              onChangeReplace={setReplaceQuery}
              onToggleReplace={() => setShowReplace((v) => !v)}
              onPrev={() => {
                if (!editor || findMatchCount === 0) return;
                const st = jumpToFindMatch(editor, findOptions.activeIndex - 1);
                if (st) setFindOptions(st.options);
              }}
              onNext={() => {
                if (!editor || findMatchCount === 0) return;
                const st = jumpToFindMatch(editor, findOptions.activeIndex + 1);
                if (st) setFindOptions(st.options);
              }}
              onReplaceOne={() => {
                if (!editor) return;
                replaceCurrentMatch(editor, replaceQuery);
                const st = getFindState(editor);
                if (st) {
                  setFindOptions(st.options);
                  setFindMatchCount(st.matches.length);
                }
              }}
              onReplaceAll={() => {
                if (!editor) return;
                replaceAllMatches(editor, replaceQuery);
                const st = getFindState(editor);
                if (st) {
                  setFindOptions(st.options);
                  setFindMatchCount(st.matches.length);
                }
              }}
              onClose={closeFind}
            />
          )}

          <TableAndColumnControls editor={editor} />

          <EditorContent editor={editor} />
        </div>
      </div>

      {slashState && (
        <SlashCommandPopup
          query={slashState.query}
          items={slashItems}
          position={slashState.position}
          onSelect={handleSelectSlash}
          onClose={() => setSlashState(null)}
        />
      )}
    </div>
  );
}

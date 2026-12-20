import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { EditorContent, useEditor } from '@tiptap/react';
import { FolderInput, RefreshCw, Save, Search } from 'lucide-react';
import { MoteApiClient } from '../api/client';
import { useStandaloneTheme } from '../hooks/useStandaloneTheme';
import { buildMoteEditorExtensions, detectEditorInlineTrigger } from '../editor/editorCore';
import {
  getFindState,
  jumpToFindMatch,
  replaceAllMatches,
  replaceCurrentMatch,
  updateFindState,
  type FindOptions,
} from '../editor/extensions/findReplace';
import { FindReplaceBar, LinkInspectorPopover, useEditorLinkInspector } from '../editor/EditorPopovers';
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
  const [scrolled, setScrolled] = useState(false);
  const frontmatterRef = useRef('');
  const lastMtimeRef = useRef(0);
  const loadSeqRef = useRef(0);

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

  const extensions = useMemo(
    () =>
      buildMoteEditorExtensions({
        includeComments: true,
        includeDocumentEmbeds: true,
        includeFindReplace: true,
      }),
    [],
  );

  const editorProps = useMemo(() => ({ attributes: { class: 'mote-prose' } }), []);

  const editor = useEditor({
    immediatelyRender: false,
    extensions,
    editorProps,
    onUpdate: ({ editor: ed }) => {
      setDirty(true);
      const st = getFindState(ed);
      if (st) {
        setFindMatchCount(st.matches.length);
        setFindRegexError(st.regexError);
      }
      const trigger = detectEditorInlineTrigger(ed, {
        allowFullWidthSlash: false,
        allowWikilink: false,
        allowDateMention: false,
      });
      if (trigger?.kind === 'slash') {
        setSlashState({
          query: trigger.query,
          from: trigger.from,
          to: trigger.to,
          position: trigger.pos,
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

  const editorRef = useRef(editor);
  editorRef.current = editor;

  const linkInspector = useEditorLinkInspector({
    editor,
    suppressed: findOpen || Boolean(slashState),
  });

  const applyFindPatch = useCallback(
    (patch: Partial<FindOptions>) => {
      setFindOptions((prev) => {
        const next = { ...prev, ...patch };
        if (editor && !editor.isDestroyed) {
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
    if (editor && !editor.isDestroyed) {
      updateFindState(editor, { query: '', activeIndex: 0 });
    }
    setFindOptions((prev) => ({ ...prev, query: '', activeIndex: 0 }));
    setFindMatchCount(0);
    setFindRegexError(null);
  }, [editor]);

  const loadFromDisk = useCallback(async () => {
    if (!window.moteDesktop) return;
    const seq = ++loadSeqRef.current;
    setErrorMsg(null);
    try {
      const boot = await window.moteDesktop.getBootstrap();
      if (seq !== loadSeqRef.current) return;
      api.setBaseUrl(boot.apiBaseUrl);
      if (boot.apiToken) api.setToken(boot.apiToken);
      setBootReady(true);
      const { content, mtimeMs } = await window.moteDesktop.readExternalFile(filePath);
      if (seq !== loadSeqRef.current) return;
      lastMtimeRef.current = mtimeMs;
      const { frontmatter, body } = splitYamlFrontmatter(content);
      frontmatterRef.current = frontmatter;
      setHasFrontmatter(Boolean(frontmatter));
      const parsed = await api.parseMarkdown(body);
      const ed = editorRef.current;
      if (seq !== loadSeqRef.current || !ed || ed.isDestroyed) return;
      ed.commands.setContent(parsed.content_json || { type: 'doc', content: [{ type: 'paragraph' }] }, {
        emitUpdate: false,
      });
      setDirty(false);
      setDiskChanged(false);
      setConfirmOverwrite(false);
      setConfirmDiscardReload(false);
      setStatus('Synced with disk');
    } catch (err) {
      const ed = editorRef.current;
      if (seq !== loadSeqRef.current || !ed || ed.isDestroyed) return;
      setStatus('Load error');
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  }, [api, filePath]);

  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    void loadFromDisk();
    return () => {
      loadSeqRef.current++;
    };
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
      if (!editor || editor.isDestroyed || !window.moteDesktop) return;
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
    if (!editor || editor.isDestroyed) return;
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
      if (!editor || editor.isDestroyed || !slashState) return;
      editor.chain().focus().deleteRange({ from: slashState.from, to: slashState.to }).run();
      setSlashState(null);
      item.run(editor);
    },
    [editor, slashState],
  );

  const filename = filePath.split(/[/\\]/).pop() || filePath;

  return (
    <div className="mote-app-bg relative flex h-full flex-col overflow-hidden">
      {/* iOS 27.3 Progressive Blur Soft-Pocket Scroll Edge */}
      <div
        aria-hidden
        className={`mote-topbar-scroll-edge mote-no-print pointer-events-none absolute top-0 right-0 left-0 z-[15] h-[76px] transition-opacity duration-[var(--mote-dur-normal)] ease-[var(--mote-ease-fade)] ${
          scrolled ? 'opacity-100' : 'opacity-0'
        }`}
      />

      {/* Floating Liquid Glass Topbar Capsules (1:1 Main Window Chrome) */}
      <header
        className={`mote-drag-region mote-no-print pointer-events-none absolute top-0 right-0 left-0 z-30 flex h-[56px] items-center justify-between gap-2 pr-4 text-xs ${
          IS_MAC ? 'pl-[84px]' : 'pl-4'
        }`}
      >
        <div className="mote-no-drag mote-glass-pill pointer-events-auto inline-flex h-[34px] min-w-0 items-center gap-2 rounded-full px-3.5">
          <span className="truncate font-semibold text-[var(--mote-fg)]">{filename}</span>
          {hasFrontmatter && (
            <span className="shrink-0 rounded-full bg-[var(--mote-accent-soft)] px-2 py-0.5 font-mono text-[10px] font-medium text-[var(--mote-accent)]">
              YAML
            </span>
          )}
          <span className="shrink-0 whitespace-nowrap text-[11.5px] text-[var(--mote-muted)]">
            {dirty ? '• Unsaved' : status}
          </span>
        </div>

        <div className="mote-no-drag pointer-events-auto flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            title={`Find in file (${modKey('CmdOrCtrl+F')})`}
            aria-label="Find in file"
            onClick={() => setFindOpen((v) => !v)}
            className={`mote-glass-pill mote-pressable inline-flex h-[32px] w-[32px] items-center justify-center rounded-full cursor-pointer ${
              findOpen
                ? 'text-[var(--mote-accent)]'
                : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Search className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={requestReloadFromDisk}
            className="mote-glass-pill mote-pressable inline-flex h-[32px] items-center gap-1.5 whitespace-nowrap rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
          >
            <RefreshCw className="h-3.5 w-3.5" /> Reload
          </button>
          <button
            type="button"
            onClick={() => void saveToMote()}
            className="mote-glass-pill mote-pressable inline-flex h-[32px] items-center gap-1.5 whitespace-nowrap rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
          >
            <FolderInput className="h-3.5 w-3.5" /> Save to Mote
          </button>
          <button
            type="button"
            title={`Save to disk (${modKey('CmdOrCtrl+S')})`}
            onClick={() => void saveToDisk()}
            className={`mote-pressable inline-flex h-[32px] items-center gap-1.5 whitespace-nowrap rounded-full px-3.5 text-[12px] font-medium cursor-pointer ${
              dirty
                ? 'mote-glass-accent'
                : 'mote-glass-pill text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
            }`}
          >
            <Save className="h-3.5 w-3.5" /> Save
          </button>
        </div>
      </header>

      <div
        data-mote-scroll="primary"
        onScroll={(e) => {
          const next = e.currentTarget.scrollTop > 8;
          if (next !== scrolled) setScrolled(next);
        }}
        className="mote-stage-veil-prose flex-1 overflow-y-auto px-8 pt-[72px] pb-10"
      >
        <div className="mote-doc-in mx-auto max-w-3xl">
          {errorMsg && (
            <div className="mote-glass-popover mb-4 flex items-center justify-between gap-3 rounded-[16px] border-red-500/35 px-4 py-2.5 text-xs text-red-600 dark:text-red-400">
              <span>{errorMsg}</span>
              <button type="button" onClick={() => setErrorMsg(null)} className="mote-glass-btn h-[26px] rounded-full px-3 text-[11.5px] font-medium cursor-pointer">
                Dismiss
              </button>
            </div>
          )}

          {confirmOverwrite && (
            <div className="mote-glass-popover mb-4 flex items-center justify-between gap-3 rounded-[16px] border-red-500/35 px-4 py-2.5 text-xs">
              <span>This file changed externally on disk. Overwrite disk copy with your edits?</span>
              <div className="flex shrink-0 gap-2">
                <button
                  type="button"
                  autoFocus
                  onClick={() => setConfirmOverwrite(false)}
                  className="mote-glass-btn h-[28px] rounded-full px-3 text-[11.5px] font-medium cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  onClick={() => void saveToDisk(true)}
                  className="mote-glass-danger h-[28px] rounded-full px-3.5 text-[11.5px] font-medium cursor-pointer"
                >
                  Overwrite Disk
                </button>
              </div>
            </div>
          )}

          {confirmDiscardReload && (
            <div className="mote-glass-popover mb-4 flex items-center justify-between gap-3 rounded-[16px] border-red-500/35 px-4 py-2.5 text-xs">
              <span>Discard your unsaved edits and reload this file from disk?</span>
              <div className="flex shrink-0 gap-2">
                <button
                  type="button"
                  autoFocus
                  onClick={() => setConfirmDiscardReload(false)}
                  className="mote-glass-btn h-[28px] rounded-full px-3 text-[11.5px] font-medium cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  onClick={() => void loadFromDisk()}
                  className="mote-glass-danger h-[28px] rounded-full px-3.5 text-[11.5px] font-medium cursor-pointer"
                >
                  Discard &amp; Reload
                </button>
              </div>
            </div>
          )}

          {diskChanged && !confirmOverwrite && !confirmDiscardReload && (
            <div className="mote-glass-popover mb-4 flex items-center justify-between gap-3 rounded-[16px] border-amber-500/35 px-4 py-2.5 text-xs">
              <span>This file changed on disk outside Mote.</span>
              <div className="flex shrink-0 gap-2">
                <button
                  type="button"
                  onClick={() => setDiskChanged(false)}
                  className="mote-glass-btn h-[28px] rounded-full px-3 text-[11.5px] font-medium cursor-pointer"
                >
                  Keep Mine
                </button>
                <button
                  type="button"
                  onClick={requestReloadFromDisk}
                  className="mote-glass-accent h-[28px] rounded-full px-3.5 text-[11.5px] font-medium cursor-pointer"
                >
                  Reload from Disk
                </button>
              </div>
            </div>
          )}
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

      <LinkInspectorPopover controller={linkInspector} />
    </div>
  );
}

import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { EditorContent, useEditor, type JSONContent } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import Underline from '@tiptap/extension-underline';
import Link from '@tiptap/extension-link';
import Highlight from '@tiptap/extension-highlight';
import { TextStyle } from '@tiptap/extension-text-style';
import Color from '@tiptap/extension-color';
import Placeholder from '@tiptap/extension-placeholder';
import TaskList from '@tiptap/extension-task-list';
import TaskItem from '@tiptap/extension-task-item';
import { Table, TableRow, TableCell, TableHeader } from '@tiptap/extension-table';
import {
  Bold,
  Code,
  Download,
  Eraser,
  EyeOff,
  Hash,
  Highlighter,
  History,
  Italic,
  Link2,
  List,
  MessageSquare,
  MoveHorizontal,
  Pin,
  Plus,
  Printer,
  Search,
  Star,
  Strikethrough,
  Trash2,
  Underline as UnderlineIcon,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { BacklinkItem, NoteDetail, UnlinkedMention } from '../types/mote';
import { tagColorClass } from '../utils/format';
import { HtmlBlockExtension } from './extensions/htmlBlock';
import { BlockMathExtension, InlineMathExtension } from './extensions/math';
import { MoteCodeBlockExtension } from './extensions/codeBlock';
import {
  CalloutExtension,
  ColumnExtension,
  ColumnListExtension,
  CommentMarkExtension,
  MoteAttachmentExtension,
  MoteCollectionExtension,
  MoteEmbedExtension,
  MoteImageExtension,
  MoteWhiteboardExtension,
  NoteLinkExtension,
  ToggleBlockContent,
  ToggleBlockExtension,
  ToggleBlockSummary,
  ToggleHeadingContent,
  ToggleHeadingExtension,
  ToggleHeadingSummary,
} from './extensions/richNodes';
import { buildSlashCommands, SlashCommandPopup, type SlashCommandItem } from './SlashMenu';
import { CommentsDrawer } from './CommentsDrawer';
import { HistoryDrawer } from './HistoryDrawer';

interface NoteEditorProps {
  noteId: string;
  heading?: string;
  compact?: boolean;
  scrollTarget?: string;
  onStatusChange?: (status: { title: string; savingState: 'saved' | 'saving' | 'error' }) => void;
}

export default function NoteEditor({ noteId, heading, compact = false, scrollTarget = 'primary', onStatusChange }: NoteEditorProps) {
  const {
    api,
    workspace,
    prefs,
    isDark,
    updatePrefs,
    navigate,
    pushToast,
    refreshWorkspace,
    sseTick,
    lastEvent,
    getNoteCached,
    setNoteCached,
  } = useWorkspace();

  const [note, setNote] = useState<NoteDetail | null>(null);
  const [title, setTitle] = useState('');
  const [tags, setTags] = useState<string[]>([]);
  const [tagInput, setTagInput] = useState('');
  const [addingTag, setAddingTag] = useState(false);
  const [loading, setLoading] = useState(true);
  const [savingState, setSavingState] = useState<'saved' | 'saving' | 'error'>('saved');

  // Panels & overlays
  const [commentsOpen, setCommentsOpen] = useState(false);
  const [draftCommentAnchor, setDraftCommentAnchor] = useState<{
    anchorType: 'inline' | 'block' | 'page';
    quote?: string;
    blockId?: string;
  } | null>(null);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [tocOpen, setTocOpen] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [replaceQuery, setReplaceQuery] = useState('');
  const [showReplace, setShowReplace] = useState(false);
  const [backlinks, setBacklinks] = useState<BacklinkItem[]>([]);
  const [unlinked, setUnlinked] = useState<UnlinkedMention[]>([]);
  const [headings, setHeadings] = useState<Array<{ text: string; level: number; pos: number }>>([]);

  // Slash & Wikilink menus
  const [slashState, setSlashState] = useState<{ query: string; pos: { top: number; left: number }; from: number } | null>(null);
  const [wikiState, setWikiState] = useState<{ query: string; pos: { top: number; left: number }; from: number } | null>(null);
  const [wikiSel, setWikiSel] = useState(0);
  const [bubblePos, setBubblePos] = useState<{ top: number; left: number } | null>(null);

  // Sync & IME guards
  const composingRef = useRef(false);
  const dirtyRef = useRef(false);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const headingTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const loadedNoteIdRef = useRef<string>('');
  const loadSeqRef = useRef(0);
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
  const titleInputRef = useRef<HTMLInputElement | null>(null);
  const backspaceToTitleRef = useRef(prefs.backspace_to_title !== false);
  backspaceToTitleRef.current = prefs.backspace_to_title !== false;
  const titleRef = useRef(title);
  titleRef.current = title;

  useEffect(() => {
    onStatusChange?.({ title, savingState });
  }, [onStatusChange, savingState, title]);

  const noteWidth = prefs.note_page_widths?.[noteId] || prefs.page_width || 'standard';
  const maxWidthClass =
    compact ? 'max-w-none' : noteWidth === 'full' ? 'max-w-none' : noteWidth === 'wide' ? 'max-w-5xl' : 'max-w-3xl';

  const persistNow = useCallback(
    async (edContent?: JSONContent, nextTitle?: string, saveSnapshot = false, targetId?: string) => {
      const id = targetId || loadedNoteIdRef.current;
      if (!id) return;
      setSavingState('saving');
      try {
        const updated = await api.updateNote(id, {
          title: nextTitle ?? titleRef.current,
          content_json: edContent,
          save_snapshot: saveSnapshot || undefined,
        });
        setNoteCached(updated);
        if (id === loadedNoteIdRef.current) {
          dirtyRef.current = false;
          setSavingState('saved');
        }
      } catch (err) {
        if (id === loadedNoteIdRef.current) setSavingState('error');
        pushToast({ kind: 'error', message: `Save failed: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [api, pushToast, setNoteCached],
  );

  const editor = useEditor({
    extensions: [
      StarterKit.configure({
        codeBlock: false,
        heading: { levels: [1, 2, 3, 4] },
      }),
      Underline,
      TextStyle,
      Color,
      Highlight.configure({ multicolor: true }),
      Link.configure({ openOnClick: false, autolink: true }),
      Placeholder.configure({ placeholder: 'Write something, type / for commands, or [[ to link…' }),
      TaskList,
      TaskItem.configure({ nested: true }),
      Table.configure({ resizable: true }),
      TableRow,
      TableHeader,
      TableCell,
      MoteCodeBlockExtension,
      HtmlBlockExtension,
      InlineMathExtension,
      BlockMathExtension,
      CalloutExtension,
      CommentMarkExtension,
      ToggleHeadingSummary,
      ToggleHeadingContent,
      ToggleHeadingExtension,
      ToggleBlockSummary,
      ToggleBlockContent,
      ToggleBlockExtension,
      ColumnExtension,
      ColumnListExtension,
      NoteLinkExtension,
      MoteImageExtension,
      MoteAttachmentExtension,
      MoteEmbedExtension,
      MoteCollectionExtension,
      MoteWhiteboardExtension,
    ],
    editorProps: {
      attributes: {
        class: 'mote-prose',
      },
      handleKeyDown: (view, event) => {
        if (event.key === 'Backspace' && backspaceToTitleRef.current) {
          const { empty, from } = view.state.selection;
          if (empty && from <= 1) {
            event.preventDefault();
            titleInputRef.current?.focus();
            const len = titleInputRef.current?.value.length ?? 0;
            titleInputRef.current?.setSelectionRange(len, len);
            return true;
          }
        }
        return false;
      },
      handleDOMEvents: {
        compositionstart: () => {
          composingRef.current = true;
          return false;
        },
        compositionend: () => {
          composingRef.current = false;
          return false;
        },
      },
      handlePaste: (_view, event) => {
        const files = Array.from(event.clipboardData?.files || []);
        const imgs = files.filter((f) => f.type.startsWith('image/'));
        if (imgs.length === 0) return false;
        event.preventDefault();
        for (const f of imgs) {
          void api
            .uploadBlob(f)
            .then((up) => {
              editor?.chain().focus().insertContent({
                type: 'moteImage',
                attrs: { sha256: up.sha256, mimeType: up.mime_type },
              }).run();
            })
            .catch((err) =>
              pushToast({ kind: 'error', message: `Paste upload failed: ${err instanceof Error ? err.message : String(err)}` }),
            );
        }
        return true;
      },
      handleDrop: (_view, event) => {
        const files = Array.from(event.dataTransfer?.files || []);
        if (files.length === 0) return false;
        event.preventDefault();
        for (const f of files) {
          void api
            .uploadBlob(f)
            .then((up) => {
              if (f.type.startsWith('image/')) {
                editor?.chain().focus().insertContent({
                  type: 'moteImage',
                  attrs: { sha256: up.sha256, mimeType: up.mime_type },
                }).run();
              } else {
                editor?.chain().focus().insertContent({
                  type: 'moteAttachment',
                  attrs: { sha256: up.sha256, filename: f.name, mimeType: up.mime_type, sizeBytes: up.size_bytes },
                }).run();
              }
            })
            .catch((err) =>
              pushToast({ kind: 'error', message: `Upload failed: ${err instanceof Error ? err.message : String(err)}` }),
            );
        }
        return true;
      },
    },
    onUpdate: ({ editor: ed }) => {
      if (!loadedNoteIdRef.current) return;
      dirtyRef.current = true;

      // Debounce TOC heading walk so rapid typing in 300-block docs stays O(1) per keystroke!
      if (headingTimerRef.current) clearTimeout(headingTimerRef.current);
      headingTimerRef.current = setTimeout(() => {
        const found: Array<{ text: string; level: number; pos: number }> = [];
        ed.state.doc.descendants((node, pos) => {
          if (node.type.name === 'heading') {
            const text = node.textContent.trim();
            if (text) found.push({ text, level: Number(node.attrs.level || 1), pos });
          } else if (node.type.name === 'toggleHeading') {
            const firstChild = node.firstChild;
            const text = firstChild ? firstChild.textContent.trim() : '';
            if (text) found.push({ text, level: Number(node.attrs.level || 2), pos });
          }
        });
        setHeadings(found);
      }, 240);

      // Detect `/` or `／` slash command or `[[` wikilink trigger
      const { from } = ed.state.selection;
      const $pos = ed.state.doc.resolve(from);
      const textBefore = $pos.parent.textBetween(0, $pos.parentOffset, undefined, '\ufffc');

      const slashMatch = /(?:^|\s)[/／]([^\s/／]*)$/.exec(textBefore);
      if (slashMatch) {
        const coords = ed.view.coordsAtPos(from);
        setSlashState({
          query: slashMatch[1] || '',
          pos: { top: coords.bottom + 6, left: coords.left },
          from: from - (slashMatch[1].length + 1),
        });
        setWikiState(null);
      } else {
        setSlashState(null);
        const wikiMatch = /\[\[([^\]]*)$/.exec(textBefore);
        if (wikiMatch) {
          const coords = ed.view.coordsAtPos(from);
          setWikiState({
            query: wikiMatch[1] || '',
            pos: { top: coords.bottom + 6, left: coords.left },
            from: from - (wikiMatch[1].length + 2),
          });
        } else {
          setWikiState(null);
        }
      }

      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      saveTimerRef.current = setTimeout(() => {
        if (!composingRef.current) {
          void persistNow(ed.getJSON());
        }
      }, 450);
    },
    onSelectionUpdate: ({ editor: ed }) => {
      const { from, to, empty } = ed.state.selection;
      if (empty || to - from < 1) {
        setBubblePos(null);
        return;
      }
      try {
        const start = ed.view.coordsAtPos(from);
        const end = ed.view.coordsAtPos(to);
        setBubblePos({
          top: Math.max(58, Math.min(start.top, end.top) - 44),
          left: Math.max(24, Math.min(window.innerWidth - 360, (start.left + end.left) / 2 - 150)),
        });
      } catch {
        setBubblePos(null);
      }
    },
  });

  // Wire HtmlBlock comment callback onto editor storage
  useEffect(() => {
    if (!editor) return;
    const storage = editor.storage as unknown as { htmlBlock?: { onCommentBlock?: (id: string) => void } };
    if (storage.htmlBlock) {
      storage.htmlBlock.onCommentBlock = (blockId: string) => {
        setDraftCommentAnchor({ anchorType: 'block', blockId });
        setCommentsOpen(true);
      };
    }
  }, [editor]);

  // Apply a NoteDetail synchronously onto the live persistent Tiptap editor (zero remount!)
  const applyDetailToEditor = useCallback(
    (detail: NoteDetail) => {
      loadedNoteIdRef.current = detail.id;
      dirtyRef.current = false;
      setNote(detail);
      setTitle(detail.title || '');
      setTags(detail.tags || []);
      setSavingState('saved');
      if (editor) {
        editor.commands.setContent(detail.content_json || { type: 'doc', content: [{ type: 'paragraph' }] }, {
          emitUpdate: false,
        });
        const found: Array<{ text: string; level: number; pos: number }> = [];
        editor.state.doc.descendants((n, pos) => {
          if (n.type.name === 'heading' && n.textContent.trim()) {
            found.push({ text: n.textContent.trim(), level: Number(n.attrs.level || 1), pos });
          } else if (n.type.name === 'toggleHeading') {
            const summary = n.firstChild?.textContent.trim();
            if (summary) found.push({ text: summary, level: Number(n.attrs.level || 2), pos });
          }
        });
        setHeadings(found);
        if (heading) {
          const targetLower = heading.trim().toLowerCase();
          const match = found.find((h) => h.text.toLowerCase() === targetLower || h.text.toLowerCase().includes(targetLower));
          if (match) {
            setTimeout(() => {
              editor.chain().setTextSelection(match.pos + 1).scrollIntoView().run();
            }, 30);
          }
        }
      }
      if (scrollContainerRef.current && !heading) {
        scrollContainerRef.current.scrollTop = 0;
      }
      setLoading(false);
    },
    [editor, heading],
  );

  // Load note content when noteId changes (instant from LRU cache; flush previous dirty note first)
  const loadNote = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    if (dirtyRef.current && loadedNoteIdRef.current && loadedNoteIdRef.current !== noteId && editor) {
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      const prevId = loadedNoteIdRef.current;
      const prevTitle = titleRef.current;
      const prevJSON = editor.getJSON();
      dirtyRef.current = false;
      void persistNow(prevJSON, prevTitle, false, prevId);
    }

    const cached = getNoteCached(noteId);
    if (cached) {
      applyDetailToEditor(cached);
    } else {
      if (!loadedNoteIdRef.current) setLoading(true);
      try {
        const detail = await api.getNote(noteId);
        if (seq !== loadSeqRef.current) return;
        setNoteCached(detail);
        applyDetailToEditor(detail);
      } catch (err) {
        if (seq !== loadSeqRef.current) return;
        pushToast({ kind: 'error', message: `Failed to load note: ${err instanceof Error ? err.message : String(err)}` });
        setLoading(false);
        return;
      }
    }

    if (!compact) {
      void Promise.all([
        api.getBacklinks(noteId).then((r) => setBacklinks(r.backlinks || [])).catch(() => {}),
        api.getUnlinkedMentions(noteId).then((r) => setUnlinked(r.unlinked_mentions || [])).catch(() => {}),
      ]);
    }
  }, [api, applyDetailToEditor, compact, editor, getNoteCached, noteId, persistNow, pushToast, setNoteCached]);

  useEffect(() => {
    void loadNote();
    return () => {
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      if (headingTimerRef.current) clearTimeout(headingTimerRef.current);
    };
  }, [loadNote]);

  // Flush dirty edits synchronously when window closes or editor unmounts
  useEffect(() => {
    const flushIfDirty = () => {
      if (dirtyRef.current && loadedNoteIdRef.current && editor) {
        dirtyRef.current = false;
        void persistNow(editor.getJSON(), titleRef.current, false, loadedNoteIdRef.current);
      }
    };
    window.addEventListener('beforeunload', flushIfDirty);
    return () => {
      window.removeEventListener('beforeunload', flushIfDirty);
      flushIfDirty();
    };
  }, [editor, persistNow]);

  // Apply external SSE updates cleanly when not composing or dirty
  useEffect(() => {
    if (!sseTick || !lastEvent || lastEvent.entity !== 'note' || lastEvent.id !== noteId) return;
    if (composingRef.current || dirtyRef.current) return;
    void api.getNote(noteId).then((fresh) => {
      setNote(fresh);
      setTitle(fresh.title || '');
      setTags(fresh.tags || []);
      if (editor && fresh.content_json && !composingRef.current && !dirtyRef.current) {
        editor.commands.setContent(fresh.content_json, { emitUpdate: false });
      }
    }).catch(() => {});
  }, [api, editor, lastEvent, noteId, sseTick]);

  // Keyboard shortcuts & native Electron menu commands (Cmd+S, Cmd+F, Cmd+Opt+F, Cmd+Shift+M, Esc)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && tocOpen) {
        e.preventDefault();
        setTocOpen(false);
        return;
      }
      const mod = e.metaKey || e.ctrlKey;
      if (mod && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (editor) void persistNow(editor.getJSON(), titleRef.current);
      } else if (mod && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        setFindOpen(true);
        setShowReplace(e.altKey);
      } else if (mod && e.shiftKey && e.key.toLowerCase() === 'm') {
        e.preventDefault();
        if (editor) {
          const { from, to, empty } = editor.state.selection;
          const quote = empty ? '' : editor.state.doc.textBetween(from, to, ' ').slice(0, 180);
          setDraftCommentAnchor({ anchorType: quote ? 'inline' : 'page', quote: quote || undefined });
        }
        setHistoryOpen(false);
        setCommentsOpen(true);
      }
    };
    const onWinCmd = (ev: Event) => {
      const cmd = (ev as CustomEvent<string>).detail;
      if (cmd === 'save') {
        if (editor) void persistNow(editor.getJSON(), titleRef.current);
      } else if (cmd === 'find') {
        setFindOpen(true);
        setShowReplace(false);
      } else if (cmd === 'find-replace') {
        setFindOpen(true);
        setShowReplace(true);
      }
    };
    window.addEventListener('keydown', onKey);
    window.addEventListener('mote:window-command', onWinCmd);
    const offDirect = window.moteDesktop?.onWindowCommand((cmd) => {
      if (cmd === 'save' && editor) void persistNow(editor.getJSON(), titleRef.current);
      else if (cmd === 'find') {
        setFindOpen(true);
        setShowReplace(false);
      } else if (cmd === 'find-replace') {
        setFindOpen(true);
        setShowReplace(true);
      }
    });
    return () => {
      window.removeEventListener('keydown', onKey);
      window.removeEventListener('mote:window-command', onWinCmd);
      offDirect?.();
    };
  }, [editor, persistNow, tocOpen]);

  const slashItems = useMemo(
    () =>
      buildSlashCommands({
        lastCodeLang: prefs.last_code_language,
        onCreateEmbeddedCanvas: async () => {
          if (!editor) return;
          try {
            const wb = await api.createWhiteboard({ title: `${titleRef.current || 'Note'} Canvas`, is_embedded: true });
            await refreshWorkspace();
            editor.chain().focus().insertContent({
              type: 'moteWhiteboard',
              attrs: { whiteboardId: wb.id, title: wb.title },
            }).run();
          } catch (err) {
            pushToast({ kind: 'error', message: `Create canvas failed: ${err instanceof Error ? err.message : String(err)}` });
          }
        },
        onInsertCollection: async () => {
          if (!editor) return;
          try {
            let target = workspace?.databases.find((d) => !d.deleted_at && !d.hidden_at);
            if (!target) {
              target = await api.createCollection({ name: `${titleRef.current || 'Note'} Table`, template: 'tasks' });
              await refreshWorkspace();
            }
            editor.chain().focus().insertContent({
              type: 'moteCollection',
              attrs: { collectionId: target.id, databaseId: target.id, title: target.name },
            }).run();
          } catch (err) {
            pushToast({ kind: 'error', message: `Embed collection failed: ${err instanceof Error ? err.message : String(err)}` });
          }
        },
      }),
    [api, editor, prefs.last_code_language, pushToast, refreshWorkspace, workspace?.databases],
  );

  const handleSlashSelect = (item: SlashCommandItem) => {
    if (!editor || !slashState) return;
    const { from } = editor.state.selection;
    editor.chain().focus().deleteRange({ from: slashState.from, to: from }).run();
    item.run(editor);
    setSlashState(null);
  };

  const wikiCandidates = useMemo(() => {
    if (!wikiState) return [];
    const q = wikiState.query.trim().toLowerCase();
    return (workspace?.notes || [])
      .filter((n) => !n.deleted_at && !n.effective_hidden && n.id !== noteId && (!q || (n.title || '').toLowerCase().includes(q)))
      .slice(0, 8);
  }, [noteId, wikiState, workspace?.notes]);

  useEffect(() => {
    setWikiSel(0);
  }, [wikiState?.query, wikiCandidates.length]);

  const insertWikilink = useCallback(
    (targetId: string, label: string) => {
      if (!editor || !wikiState) return;
      const { from } = editor.state.selection;
      editor
        .chain()
        .focus()
        .deleteRange({ from: wikiState.from, to: from })
        .insertContent({
          type: 'noteLink',
          attrs: { targetId, label, rawTarget: label, trigger: 'wikilink' },
        })
        .insertContent(' ')
        .run();
      setWikiState(null);
    },
    [editor, wikiState],
  );

  // Keyboard navigation for [[Wikilink]] popup
  useEffect(() => {
    if (!wikiState || wikiCandidates.length === 0) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setWikiSel((i) => (i + 1) % wikiCandidates.length);
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setWikiSel((i) => (i - 1 + wikiCandidates.length) % wikiCandidates.length);
      } else if (e.key === 'Enter') {
        e.preventDefault();
        const chosen = wikiCandidates[wikiSel];
        if (chosen) insertWikilink(chosen.id, chosen.title || 'Untitled');
      } else if (e.key === 'Escape') {
        e.preventDefault();
        setWikiState(null);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [insertWikilink, wikiCandidates, wikiSel, wikiState]);

  const handleReplaceAll = () => {
    if (!editor || !findQuery) return;
    const json = editor.getJSON();
    const walk = (n: JSONContent): JSONContent => {
      if (n.text) {
        return { ...n, text: n.text.split(findQuery).join(replaceQuery) };
      }
      if (n.content) {
        return { ...n, content: n.content.map(walk) };
      }
      return n;
    };
    const next = walk(json);
    editor.commands.setContent(next);
    void persistNow(next);
    pushToast({ kind: 'success', message: `Replaced all occurrences of "${findQuery}"` });
  };

  const handleAddTag = async () => {
    const clean = tagInput.trim().replace(/^#/, '');
    if (!clean || tags.includes(clean)) {
      setTagInput('');
      setAddingTag(false);
      return;
    }
    const prev = tags;
    const next = [...tags, clean];
    setTags(next);
    setTagInput('');
    setAddingTag(false);
    try {
      await api.updateNote(noteId, { tags: next });
      await refreshWorkspace();
    } catch (err) {
      setTags(prev);
      pushToast({ kind: 'error', message: `Add tag failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleRemoveTag = async (t: string) => {
    const prev = tags;
    const next = tags.filter((x) => x !== t);
    setTags(next);
    try {
      await api.updateNote(noteId, { tags: next });
      await refreshWorkspace();
      pushToast({
        kind: 'undo',
        message: `Removed tag #${t}`,
        onUndo: async () => {
          setTags(prev);
          await api.updateNote(noteId, { tags: prev });
          await refreshWorkspace();
        },
      });
    } catch (err) {
      setTags(prev);
      pushToast({ kind: 'error', message: `Remove tag failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleToggleFavorite = async () => {
    if (!note) return;
    const prev = note.pinned;
    const next = !prev;
    setNote({ ...note, pinned: next });
    try {
      await api.updateNote(noteId, { pinned: next });
      await refreshWorkspace();
    } catch (err) {
      setNote({ ...note, pinned: prev });
      pushToast({ kind: 'error', message: `Favorite update failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleToggleHidden = async () => {
    if (!note) return;
    const nextHidden = !note.hidden_at;
    try {
      await api.updateNote(noteId, { hidden: nextHidden });
      if (nextHidden) void window.moteDesktop?.unpinNote(noteId);
      await refreshWorkspace();
      pushToast({
        kind: 'undo',
        message: nextHidden ? 'Moved note to Hidden Space' : 'Restored from Hidden Space',
        onUndo: async () => {
          await api.updateNote(noteId, { hidden: !nextHidden });
          await refreshWorkspace();
        },
      });
      if (nextHidden) navigate({ kind: 'home' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Update failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleDeleteNote = async () => {
    try {
      await api.deleteNote(noteId);
      void window.moteDesktop?.unpinNote(noteId);
      await refreshWorkspace();
      navigate({ kind: 'home' });
      pushToast({
        kind: 'undo',
        message: `Moved "${title || 'Untitled'}" to Trash`,
        onUndo: async () => {
          await api.restoreNote(noteId);
          await refreshWorkspace();
          navigate({ kind: 'note', noteId });
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const cyclePageWidth = () => {
    const order: Array<'standard' | 'wide' | 'full'> = ['standard', 'wide', 'full'];
    const next = order[(order.indexOf(noteWidth) + 1) % order.length];
    void updatePrefs({
      note_page_widths: { ...(prefs.note_page_widths || {}), [noteId]: next },
    });
  };

  const handleExportMD = async () => {
    try {
      if (dirtyRef.current && editor) await persistNow(editor.getJSON(), titleRef.current);
      const md = await api.exportNoteMarkdown(noteId);
      if (window.moteDesktop) {
        const saved = await window.moteDesktop.saveFile({
          title: 'Export Markdown',
          defaultPath: `${(title || 'note').replace(/[/\\:*?"<>|]/g, '_')}.md`,
          content: md,
          filters: [{ name: 'Markdown', extensions: ['md'] }],
        });
        if (saved) pushToast({ kind: 'success', message: 'Exported Markdown' });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Export failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleExportPDF = async () => {
    try {
      if (dirtyRef.current && editor) await persistNow(editor.getJSON(), titleRef.current);
      if (window.moteDesktop) {
        const bytes = await api.exportNotePdf(noteId, isDark ? 'dark' : 'light');
        const saved = await window.moteDesktop.saveFile({
          title: 'Export PDF',
          defaultPath: `${(title || 'note').replace(/[/\\:*?"<>|]/g, '_')}.pdf`,
          content: bytes,
          filters: [{ name: 'PDF Document', extensions: ['pdf'] }],
        });
        if (saved) pushToast({ kind: 'success', message: 'Exported PDF' });
      } else {
        window.print();
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `PDF export failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  return (
    <div data-active-note-id={note?.id || ''} className="relative flex h-full min-h-0 flex-1 overflow-hidden">
      {/* Main document scroll area */}
      <div
        ref={scrollContainerRef}
        data-mote-scroll={scrollTarget}
        className="relative flex-1 overflow-y-auto px-6 pb-28 pt-5 md:px-10"
      >
        {/* Subtle note utility bar */}
        {!compact && (
          <div className={`mote-no-print mx-auto mb-3 flex items-center justify-between gap-2 ${maxWidthClass}`}>
            <div className="flex items-center gap-2 text-xs text-[var(--mote-muted)]">
              <span>{savingState === 'saving' ? 'Saving…' : savingState === 'error' ? 'Save error' : 'Saved'}</span>
            </div>
            <div className="flex items-center gap-0.5 text-[var(--mote-muted)]">
              <button
                type="button"
                title={note?.pinned ? 'Remove from Favorites' : 'Add to Favorites'}
                onClick={() => void handleToggleFavorite()}
                className={`rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${note?.pinned ? 'text-amber-500' : ''}`}
              >
                <Star className="h-4 w-4" fill={note?.pinned ? 'currentColor' : 'none'} />
              </button>
              <button
                type="button"
                title="Pin to desktop floating window"
                onClick={() => void window.moteDesktop?.pinNote(noteId)}
                className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Pin className="h-4 w-4" />
              </button>
              <button
                type="button"
                title={`Page width: ${noteWidth}`}
                onClick={cyclePageWidth}
                className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <MoveHorizontal className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Outline"
                onClick={() => setTocOpen((v) => !v)}
                className={`rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${tocOpen ? 'text-[var(--mote-accent)]' : ''}`}
              >
                <List className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Find in page (⌘F)"
                onClick={() => setFindOpen((v) => !v)}
                className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Search className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Comments (⌘⇧M)"
                onClick={() => {
                  setHistoryOpen(false);
                  setCommentsOpen((v) => !v);
                }}
                className={`rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${commentsOpen ? 'text-[var(--mote-amber)]' : ''}`}
              >
                <MessageSquare className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Version History"
                onClick={() => {
                  setCommentsOpen(false);
                  setHistoryOpen((v) => !v);
                }}
                className={`rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${historyOpen ? 'text-[var(--mote-accent)]' : ''}`}
              >
                <History className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Copy mote:// deep link"
                onClick={() => {
                  void navigator.clipboard.writeText(`mote://note/${noteId}`);
                  pushToast({ kind: 'success', message: 'Link copied' });
                }}
                className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Link2 className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Export Markdown"
                onClick={() => void handleExportMD()}
                className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Download className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Export PDF"
                onClick={() => void handleExportPDF()}
                className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Printer className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Hide note"
                onClick={() => void handleToggleHidden()}
                className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <EyeOff className="h-4 w-4" />
              </button>
              <button
                type="button"
                title="Move to Trash"
                onClick={() => void handleDeleteNote()}
                className="rounded-lg p-1.5 hover:bg-red-500/12 hover:text-red-500 cursor-pointer"
              >
                <Trash2 className="h-4 w-4" />
              </button>
            </div>
          </div>
        )}

        {/* Find & Replace floating bar */}
        {findOpen && (
          <div className="mote-glass mote-no-print sticky top-2 z-30 mx-auto mb-3 flex max-w-lg flex-wrap items-center gap-2 rounded-xl px-3 py-2 shadow-lg">
            <Search className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            <input
              autoFocus
              value={findQuery}
              onChange={(e) => setFindQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') setFindOpen(false);
              }}
              placeholder="Find in note…"
              className="min-w-[140px] flex-1 bg-transparent text-xs outline-none"
            />
            {showReplace && (
              <>
                <input
                  value={replaceQuery}
                  onChange={(e) => setReplaceQuery(e.target.value)}
                  placeholder="Replace with…"
                  className="min-w-[120px] flex-1 rounded border border-[var(--mote-border)] bg-transparent px-2 py-0.5 text-xs outline-none"
                />
                <button
                  type="button"
                  onClick={handleReplaceAll}
                  className="rounded-md bg-[var(--mote-accent)] px-2 py-0.5 text-xs text-white cursor-pointer"
                >
                  Replace all
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => setShowReplace((v) => !v)}
              className="text-[11px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              {showReplace ? 'Hide replace' : 'Replace'}
            </button>
            <button
              type="button"
              onClick={() => setFindOpen(false)}
              className="rounded p-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {/* Floating Outline TOC (anchored inside editor pane — never overlaps docked Sidebar) */}
        {tocOpen && headings.length > 0 && (
          <div className="mote-glass mote-no-print sticky top-3 left-3 z-30 float-left mr-4 max-h-[60vh] w-56 overflow-y-auto rounded-xl p-2.5 shadow-lg">
            <div className="mb-1.5 flex items-center justify-between text-[11px] font-semibold uppercase tracking-wide text-[var(--mote-muted)]">
              <span>Outline</span>
              <button type="button" onClick={() => setTocOpen(false)} className="cursor-pointer">
                <X className="h-3 w-3" />
              </button>
            </div>
            <div className="space-y-0.5">
              {headings.map((h, idx) => (
                <button
                  key={`${h.pos}-${idx}`}
                  type="button"
                  onClick={() => editor?.chain().focus().setTextSelection(h.pos + 1).scrollIntoView().run()}
                  style={{ paddingLeft: `${(h.level - 1) * 10 + 6}px` }}
                  className="block w-full truncate rounded-md py-1 pr-2 text-left text-xs text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  {h.text}
                </button>
              ))}
            </div>
          </div>
        )}

        <div className={`mx-auto ${maxWidthClass}`}>
          {/* Document Title */}
          <input
            ref={titleInputRef}
            value={title}
            onChange={(e) => {
              const v = e.target.value;
              setTitle(v);
              dirtyRef.current = true;
              if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
              saveTimerRef.current = setTimeout(() => {
                if (editor) void persistNow(editor.getJSON(), v);
              }, 450);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                editor?.commands.focus('start');
              }
            }}
            placeholder="Untitled"
            className="w-full bg-transparent text-3xl font-bold tracking-tight outline-none placeholder:text-[var(--mote-muted)]/45"
          />

          {/* Chromatic Tags Bar */}
          {!compact && (
            <div className="mt-2.5 mb-5 flex flex-wrap items-center gap-1.5">
              {tags.map((t) => (
                <span
                  key={t}
                  className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium ${tagColorClass(t)}`}
                >
                  <Hash className="h-3 w-3 opacity-70" />
                  {t}
                  <button
                    type="button"
                    aria-label={`Remove tag ${t}`}
                    onClick={() => void handleRemoveTag(t)}
                    className="ml-0.5 opacity-60 hover:opacity-100 cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </span>
              ))}
              {addingTag ? (
                <input
                  autoFocus
                  value={tagInput}
                  onChange={(e) => setTagInput(e.target.value)}
                  onBlur={() => {
                    setTagInput('');
                    setAddingTag(false);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void handleAddTag();
                    } else if (e.key === 'Escape') {
                      setTagInput('');
                      setAddingTag(false);
                    }
                  }}
                  placeholder="tag name…"
                  className="w-28 rounded-full border border-[var(--mote-accent)] bg-transparent px-2.5 py-0.5 text-xs outline-none"
                />
              ) : (
                <button
                  type="button"
                  onClick={() => setAddingTag(true)}
                  className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <Plus className="h-3 w-3" />
                  Tag
                </button>
              )}
            </div>
          )}

          {/* Block Editor Canvas (keep EditorContent persistently mounted for zero-flicker note switches) */}
          {loading && !note ? (
            <div className="py-12 text-sm text-[var(--mote-muted)]">Loading document…</div>
          ) : (
            <EditorContent editor={editor} />
          )}

          {/* Backlinks & Unlinked Mentions */}
          {!compact && (backlinks.length > 0 || unlinked.length > 0) && (
            <div className="mote-no-print mt-12 border-t border-[var(--mote-border)] pt-6">
              {backlinks.length > 0 && (
                <div className="mb-4">
                  <div className="mb-2 text-xs font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                    Linked References ({backlinks.length})
                  </div>
                  <div className="space-y-1.5">
                    {backlinks.map((bl, idx) => (
                      <button
                        key={`${bl.note_id}-${idx}`}
                        type="button"
                        onClick={(e) =>
                          navigate(
                            { kind: 'note', noteId: bl.note_id, heading: bl.heading || undefined },
                            { split: e.metaKey || e.ctrlKey },
                          )
                        }
                        className="mote-card block w-full rounded-xl p-3 text-left transition-colors hover:border-[var(--mote-accent)] cursor-pointer"
                      >
                        <div className="text-sm font-medium">{bl.title || 'Untitled'}</div>
                        {(bl.context || bl.excerpt) && (
                          <p className="mt-0.5 line-clamp-2 text-xs text-[var(--mote-muted)]">{bl.context || bl.excerpt}</p>
                        )}
                      </button>
                    ))}
                  </div>
                </div>
              )}

              {unlinked.length > 0 && (
                <div>
                  <div className="mb-2 text-xs font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                    Unlinked Mentions ({unlinked.length})
                  </div>
                  <div className="space-y-1.5">
                    {unlinked.map((u) => (
                      <div key={u.source_note_id} className="mote-card flex items-center justify-between gap-3 rounded-xl p-3">
                        <div className="min-w-0">
                          <div className="truncate text-sm font-medium">{u.source_title || 'Untitled'}</div>
                          <p className="truncate text-xs text-[var(--mote-muted)]">{u.context}</p>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            try {
                              await api.linkMention(noteId, u.source_note_id);
                              pushToast({ kind: 'success', message: `Linked mention from "${u.source_title}"` });
                              void loadNote();
                            } catch (err) {
                              pushToast({ kind: 'error', message: `Link failed: ${err instanceof Error ? err.message : String(err)}` });
                            }
                          }}
                          className="shrink-0 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-xs font-medium text-[var(--mote-accent)] hover:opacity-85 cursor-pointer"
                        >
                          Link
                        </button>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      </div>

      {/* Floating Selection Formatting Toolbar */}
      {editor && bubblePos && (
        <div
          style={{ top: bubblePos.top, left: bubblePos.left }}
          onMouseDown={(e) => e.preventDefault()}
          className="mote-glass mote-no-print fixed z-40 flex items-center gap-0.5 rounded-xl px-1.5 py-1 shadow-xl"
        >
          <button
            type="button"
            title="Bold"
            onClick={() => editor.chain().focus().toggleBold().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('bold') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Bold className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Italic"
            onClick={() => editor.chain().focus().toggleItalic().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('italic') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Italic className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Underline"
            onClick={() => editor.chain().focus().toggleUnderline().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('underline') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <UnderlineIcon className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Strikethrough"
            onClick={() => editor.chain().focus().toggleStrike().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('strike') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Strikethrough className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Inline Code"
            onClick={() => editor.chain().focus().toggleCode().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('code') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Code className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Highlight"
            onClick={() => editor.chain().focus().toggleHighlight({ color: '#fef08a' }).run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('highlight') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Highlighter className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Clear formatting"
            onClick={() => editor.chain().focus().unsetAllMarks().run()}
            className="rounded-lg p-1.5 hover:bg-zinc-500/10 cursor-pointer"
          >
            <Eraser className="h-3.5 w-3.5" />
          </button>
          <div className="mx-0.5 h-4 w-px bg-[var(--mote-border)]" />
          <button
            type="button"
            title="Comment on selection (⌘⇧M)"
            onClick={() => {
              const { from, to } = editor.state.selection;
              const quote = editor.state.doc.textBetween(from, to, ' ').slice(0, 180);
              setDraftCommentAnchor({ anchorType: 'inline', quote });
              setHistoryOpen(false);
              setCommentsOpen(true);
              setBubblePos(null);
            }}
            className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--mote-amber)] hover:bg-[var(--mote-amber-soft)] cursor-pointer"
          >
            <MessageSquare className="h-3.5 w-3.5" />
            Comment
          </button>
        </div>
      )}

      {/* Slash Menu */}
      {slashState && (
        <SlashCommandPopup
          query={slashState.query}
          items={slashItems}
          position={slashState.pos}
          onSelect={handleSlashSelect}
          onClose={() => setSlashState(null)}
        />
      )}

      {/* [[Wikilink]] Popup */}
      {wikiState && wikiCandidates.length > 0 && (
        <div
          style={{
            top: Math.min(wikiState.pos.top, window.innerHeight - 260),
            left: Math.min(wikiState.pos.left, window.innerWidth - 260),
          }}
          className="mote-glass fixed z-50 max-h-60 w-60 overflow-y-auto rounded-xl p-1.5 shadow-xl"
        >
          <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            Link Note
          </div>
          {wikiCandidates.map((n, idx) => (
            <button
              key={n.id}
              ref={(el) => {
                if (idx === wikiSel && el) el.scrollIntoView({ block: 'nearest' });
              }}
              type="button"
              onMouseEnter={() => setWikiSel(idx)}
              onMouseDown={(e) => {
                e.preventDefault();
                insertWikilink(n.id, n.title || 'Untitled');
              }}
              className={`block w-full truncate rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                idx === wikiSel
                  ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] font-medium'
                  : 'hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-accent)]'
              }`}
            >
              {n.title || 'Untitled'}
            </button>
          ))}
        </div>
      )}

      {/* Side-by-Side Margin Comments Drawer */}
      {commentsOpen && !compact && (
        <CommentsDrawer
          noteId={noteId}
          draftAnchor={draftCommentAnchor}
          onClearDraftAnchor={() => setDraftCommentAnchor(null)}
          onClose={() => setCommentsOpen(false)}
        />
      )}

      {/* Version History Drawer */}
      {historyOpen && !compact && (
        <HistoryDrawer
          noteId={noteId}
          currentPlainText={editor?.getText() || ''}
          onSaveSnapshot={async () => {
            if (editor) await persistNow(editor.getJSON(), titleRef.current, true);
          }}
          onRestored={loadNote}
          onClose={() => setHistoryOpen(false)}
        />
      )}
    </div>
  );
}

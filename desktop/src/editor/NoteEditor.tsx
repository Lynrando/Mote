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
  ChevronRight,
  FilePlus2,
  Folder as FolderIcon,
  Hash,
  History,
  ImagePlus,
  Layers,
  ListTree,
  MessageSquare,
  MoveHorizontal,
  Pin,
  Plus,
  RotateCcw,
  Star,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import type { BacklinkItem, CommentThread, FolderInfo, NoteDetail, RevisionSummary, UnlinkedMention } from '../types/mote';
import { computeLineDiff, formatRelativeTime, tagColorClass } from '../utils/format';
import { HtmlBlockExtension } from './extensions/htmlBlock';
import { BlockMathExtension, InlineMathExtension } from './extensions/math';
import { MoteCodeBlockExtension } from './extensions/codeBlock';
import {
  FindReplaceExtension,
  getFindState,
  jumpToFindMatch,
  replaceAllMatches,
  replaceCurrentMatch,
  updateFindState,
  type FindOptions,
} from './extensions/findReplace';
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
import { CommentsDrawer, type DraftCommentAnchor } from './CommentsDrawer';
import { HistoryDrawer } from './HistoryDrawer';
import { BlockHandleMenu } from './BlockHandleMenu';
import { TableAndColumnControls } from './TableAndColumnControls';
import {
  BubbleFormattingToolbar,
  DateMentionPopup,
  DocumentInfoModal,
  FindReplaceBar,
  NoteDocumentMenu,
  type DateMentionOption,
} from './EditorPopovers';
import { RecordPropertiesSection } from '../views/collections/RecordPropertiesPanel';

interface NoteEditorProps {
  noteId: string;
  heading?: string;
  compact?: boolean;
  scrollTarget?: string;
  useGlobalTopbar?: boolean;
  onStatusChange?: (status: { title: string; savingState: 'saved' | 'saving' | 'error' }) => void;
}

const IMAGE_URL_RE = /^https?:\/\/\S+\.(?:png|jpe?g|gif|webp|avif|svg)(?:\?\S*)?$/i;

function looksLikeMarkdown(text: string): boolean {
  if (!text || text.length < 3) return false;
  return (
    /^#{1,4}\s+\S/m.test(text) ||
    /^[-*+]\s+\[[ xX]\]\s/m.test(text) ||
    /^```/m.test(text) ||
    /^\|.+\|\s*$/m.test(text) ||
    /\$\$[\s\S]+?\$\$/.test(text) ||
    /\[\[[^\]\n]+\]\]/.test(text) ||
    /^>\s+\S/m.test(text) ||
    (/\n/.test(text) && (/^[-*+]\s+\S/m.test(text) || /^\d+\.\s+\S/m.test(text) || /\*\*[^*\n]+\*\*/.test(text)))
  );
}

export default function NoteEditor({
  noteId,
  heading,
  compact = false,
  scrollTarget = 'primary',
  useGlobalTopbar = false,
  onStatusChange,
}: NoteEditorProps) {
  const {
    api,
    workspace,
    prefs,
    desktopSettings,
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
  const [tagSel, setTagSel] = useState(0);
  const [loading, setLoading] = useState(true);
  const [savingState, setSavingState] = useState<'saved' | 'saving' | 'error'>('saved');
  const [showSavedBriefly, setShowSavedBriefly] = useState(false);
  const savedFlashTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const coverInputRef = useRef<HTMLInputElement | null>(null);

  // Panels, modes & overlays
  const [commentsOpen, setCommentsOpen] = useState(false);
  const [draftCommentAnchor, setDraftCommentAnchor] = useState<DraftCommentAnchor | null>(null);
  const [activeCommentThreadId, setActiveCommentThreadId] = useState<string | null>(null);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [previewRev, setPreviewRev] = useState<RevisionSummary | null>(null);
  const [previewDiffMode, setPreviewDiffMode] = useState(false);
  const [tocOpen, setTocOpen] = useState(false);
  const [focusMode, setFocusMode] = useState(false);
  const [docInfoOpen, setDocInfoOpen] = useState(false);
  const [collectionPickerOpen, setCollectionPickerOpen] = useState(false);
  const [newEmbedColName, setNewEmbedColName] = useState('');
  const [newEmbedColTpl, setNewEmbedColTpl] = useState<'tasks' | 'reading' | 'meetings' | 'blank'>('tasks');

  // Find & Replace (backed by FindReplaceExtension decorations)
  const [findOpen, setFindOpen] = useState(false);
  const [findOpts, setFindOpts] = useState<FindOptions>({
    query: '',
    caseSensitive: false,
    wholeWord: false,
    useRegex: false,
    activeIndex: 0,
  });
  const [findMatchCount, setFindMatchCount] = useState(0);
  const [findRegexError, setFindRegexError] = useState<string | null>(null);
  const [replaceQuery, setReplaceQuery] = useState('');
  const [showReplace, setShowReplace] = useState(false);

  const [backlinks, setBacklinks] = useState<BacklinkItem[]>([]);
  const [unlinked, setUnlinked] = useState<UnlinkedMention[]>([]);
  const [headings, setHeadings] = useState<Array<{ text: string; level: number; pos: number }>>([]);

  // Slash, Wikilink / Embed, and @ Date Mention menus
  const [slashState, setSlashState] = useState<{ query: string; pos: { top: number; left: number }; from: number } | null>(null);
  const [wikiState, setWikiState] = useState<{
    query: string;
    pos: { top: number; left: number };
    from: number;
    embed: boolean;
  } | null>(null);
  const [wikiSel, setWikiSel] = useState(0);
  const [dateMentionState, setDateMentionState] = useState<{ query: string; pos: { top: number; left: number }; from: number } | null>(null);
  const [bubblePos, setBubblePos] = useState<{ top: number; left: number } | null>(null);
  const [bubbleLinkOpen, setBubbleLinkOpen] = useState(false);

  // Sync & IME guards
  const composingRef = useRef(false);
  const dirtyRef = useRef(false);
  const editSeqRef = useRef(0);
  const lastLocalSaveAtRef = useRef(0);
  const previewingRef = useRef(false);
  previewingRef.current = Boolean(previewRev);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const headingTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const loadedNoteIdRef = useRef<string>('');
  const loadSeqRef = useRef(0);
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
  const titleInputRef = useRef<HTMLInputElement | null>(null);
  const backspaceToTitleRef = useRef(prefs.backspace_to_title !== false);
  backspaceToTitleRef.current = prefs.backspace_to_title !== false;
  const autoLocalizeRef = useRef(desktopSettings.auto_localize_images !== false);
  autoLocalizeRef.current = desktopSettings.auto_localize_images !== false;
  const titleRef = useRef(title);
  titleRef.current = title;

  useEffect(() => {
    onStatusChange?.({ title, savingState });
  }, [onStatusChange, savingState, title]);

  const noteWidth = prefs.note_page_widths?.[noteId] || prefs.page_width || 'standard';
  const maxWidthClass =
    compact ? 'max-w-none' : noteWidth === 'full' ? 'max-w-none' : noteWidth === 'wide' ? 'max-w-5xl' : 'max-w-3xl';

  // Folder breadcrumbs for current note
  const folderBreadcrumbs = useMemo(() => {
    if (!note?.folder_id || !workspace?.folders) return [] as FolderInfo[];
    const byId = new Map(workspace.folders.map((f) => [f.id, f]));
    const chain: FolderInfo[] = [];
    let cur = byId.get(note.folder_id);
    const seen = new Set<string>();
    while (cur && !seen.has(cur.id)) {
      seen.add(cur.id);
      chain.unshift(cur);
      cur = cur.parent_id ? byId.get(cur.parent_id) : undefined;
    }
    return chain;
  }, [note?.folder_id, workspace?.folders]);

  const activeFolders = useMemo(
    () => (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden),
    [workspace?.folders],
  );

  const openCommentCount = workspace?.comment_counts?.[noteId] ?? note?.open_comment_count ?? 0;

  const persistNow = useCallback(
    async (edContent?: JSONContent, nextTitle?: string, saveSnapshot = false, targetId?: string) => {
      const id = targetId || loadedNoteIdRef.current;
      if (!id || previewingRef.current) return;
      const seqAtSave = editSeqRef.current;
      lastLocalSaveAtRef.current = Date.now();
      setSavingState('saving');
      try {
        const updated = await api.updateNote(id, {
          title: nextTitle ?? titleRef.current,
          content_json: edContent,
          save_snapshot: saveSnapshot || undefined,
        });
        lastLocalSaveAtRef.current = Date.now();
        setNoteCached(updated);
        if (id === loadedNoteIdRef.current && editSeqRef.current === seqAtSave) {
          dirtyRef.current = false;
          setSavingState('saved');
          setShowSavedBriefly(true);
          if (savedFlashTimerRef.current) clearTimeout(savedFlashTimerRef.current);
          savedFlashTimerRef.current = setTimeout(() => setShowSavedBriefly(false), 1500);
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
      Placeholder.configure({ placeholder: 'Write something, type / for commands, [[ to link, or @ for dates…' }),
      TaskList,
      TaskItem.configure({ nested: true }),
      Table.configure({ resizable: true }),
      TableRow,
      TableHeader,
      TableCell,
      FindReplaceExtension,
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
      handleClick: (_view, _pos, event) => {
        const target = event.target as HTMLElement | null;
        const markEl = target?.closest<HTMLElement>('[data-comment-thread]');
        if (markEl) {
          const threadId = markEl.getAttribute('data-comment-thread');
          if (threadId) {
            setActiveCommentThreadId(threadId);
            setHistoryOpen(false);
            setCommentsOpen(true);
            return false;
          }
        }
        return false;
      },
      handleKeyDown: (view, event) => {
        if (event.key === 'Backspace' && backspaceToTitleRef.current && !previewingRef.current) {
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
        if (previewingRef.current) return true;
        const files = Array.from(event.clipboardData?.files || []);
        const imgs = files.filter((f) => f.type.startsWith('image/'));
        if (imgs.length > 0) {
          event.preventDefault();
          for (const f of imgs) {
            void api
              .uploadBlob(f)
              .then((up) => {
                editor
                  ?.chain()
                  .focus()
                  .insertContent({
                    type: 'moteImage',
                    attrs: { sha256: up.sha256, mimeType: up.mime_type, width: up.width ?? null, height: up.height ?? null },
                  })
                  .run();
              })
              .catch((err) =>
                pushToast({ kind: 'error', message: `Paste upload failed: ${err instanceof Error ? err.message : String(err)}` }),
              );
          }
          return true;
        }

        const plain = event.clipboardData?.getData('text/plain') || '';
        const html = event.clipboardData?.getData('text/html') || '';

        // Auto-localize pasted remote image URL when enabled
        const trimmed = plain.trim();
        if (!html && autoLocalizeRef.current && IMAGE_URL_RE.test(trimmed)) {
          event.preventDefault();
          void api
            .fetchBlobFromUrl(trimmed)
            .then((up) => {
              editor
                ?.chain()
                .focus()
                .insertContent({
                  type: 'moteImage',
                  attrs: { sha256: up.sha256, mimeType: up.mime_type, width: up.width ?? null, height: up.height ?? null },
                })
                .run();
            })
            .catch(() => {
              // Fall back to inserting raw link text honestly
              editor?.chain().focus().insertContent(trimmed).run();
            });
          return true;
        }

        // Structured Markdown paste parsing (when clipboard has plain Markdown and cursor is not inside a codeBlock)
        if (plain && !html && editor && !editor.isActive('codeBlock') && looksLikeMarkdown(plain)) {
          event.preventDefault();
          void api
            .parseMarkdown(plain)
            .then((parsed) => {
              const nodes = parsed.content_json?.content;
              if (Array.isArray(nodes) && nodes.length > 0) {
                editor.chain().focus().insertContent(nodes).run();
              } else {
                editor.chain().focus().insertContent(plain).run();
              }
            })
            .catch(() => {
              editor.chain().focus().insertContent(plain).run();
            });
          return true;
        }

        return false;
      },
      handleDrop: (_view, event) => {
        if (previewingRef.current) return true;
        const files = Array.from(event.dataTransfer?.files || []);
        if (files.length === 0) return false;
        event.preventDefault();
        for (const f of files) {
          void api
            .uploadBlob(f)
            .then((up) => {
              if (f.type.startsWith('image/')) {
                editor
                  ?.chain()
                  .focus()
                  .insertContent({
                    type: 'moteImage',
                    attrs: { sha256: up.sha256, mimeType: up.mime_type, width: up.width ?? null, height: up.height ?? null },
                  })
                  .run();
              } else {
                editor
                  ?.chain()
                  .focus()
                  .insertContent({
                    type: 'moteAttachment',
                    attrs: { sha256: up.sha256, filename: f.name, mimeType: up.mime_type, sizeBytes: up.size_bytes },
                  })
                  .run();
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
      if (!loadedNoteIdRef.current || previewingRef.current) return;
      editSeqRef.current++;
      dirtyRef.current = true;

      // Sync live find match count if Find bar is open
      const fState = getFindState(ed);
      if (fState && fState.options.query) {
        setFindMatchCount(fState.matches.length);
        setFindRegexError(fState.regexError);
      }

      // Debounce TOC heading walk so rapid typing in 300-block docs stays O(1) per keystroke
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

      // Detect `/` slash command, `![[` embed, `[[` wikilink, or `@` date mention trigger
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
        setDateMentionState(null);
      } else {
        setSlashState(null);
        const wikiMatch = /(!?)\[\[([^\]]*)$/.exec(textBefore);
        if (wikiMatch) {
          const coords = ed.view.coordsAtPos(from);
          const isEmbed = wikiMatch[1] === '!';
          setWikiState({
            query: wikiMatch[2] || '',
            pos: { top: coords.bottom + 6, left: coords.left },
            from: from - (wikiMatch[2].length + (isEmbed ? 3 : 2)),
            embed: isEmbed,
          });
          setDateMentionState(null);
        } else {
          setWikiState(null);
          const dateMatch = /(?:^|\s)@([a-zA-Z]*)$/.exec(textBefore);
          if (dateMatch) {
            const coords = ed.view.coordsAtPos(from);
            setDateMentionState({
              query: dateMatch[1] || '',
              pos: { top: coords.bottom + 6, left: coords.left },
              from: from - (dateMatch[1].length + 1),
            });
          } else {
            setDateMentionState(null);
          }
        }
      }

      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      saveTimerRef.current = setTimeout(() => {
        if (!composingRef.current && !previewingRef.current) {
          void persistNow(ed.getJSON());
        }
      }, 450);
    },
    onSelectionUpdate: ({ editor: ed }) => {
      if (previewingRef.current) {
        setBubblePos(null);
        return;
      }
      const { from, to, empty } = ed.state.selection;
      if (empty || to - from < 1) {
        setBubblePos(null);
        setBubbleLinkOpen(false);
        return;
      }
      try {
        const start = ed.view.coordsAtPos(from);
        const end = ed.view.coordsAtPos(to);
        setBubblePos({
          top: Math.max(54, Math.min(start.top, end.top) - 46),
          left: Math.max(16, Math.min(window.innerWidth - 460, (start.left + end.left) / 2 - 200)),
        });
      } catch {
        setBubblePos(null);
      }
    },
  });

  // Toggle read-only mode cleanly when previewing a Version History snapshot
  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    if (previewRev) {
      editor.setEditable(false);
      if (previewRev.content_json) {
        editor.commands.setContent(previewRev.content_json, { emitUpdate: false });
      }
    } else {
      editor.setEditable(true);
      if (note?.content_json && loadedNoteIdRef.current === note.id) {
        editor.commands.setContent(note.content_json, { emitUpdate: false });
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [editor, previewRev]);

  // Wire HtmlBlock comment callback onto editor storage
  useEffect(() => {
    if (!editor) return;
    const storage = editor.storage as unknown as { htmlBlock?: { onCommentBlock?: (id: string) => void } };
    if (storage.htmlBlock) {
      storage.htmlBlock.onCommentBlock = (blockId: string) => {
        setDraftCommentAnchor({ anchorType: 'block', blockId });
        setHistoryOpen(false);
        setCommentsOpen(true);
      };
    }
  }, [editor]);

  // Apply a NoteDetail synchronously onto the live persistent Tiptap editor (zero remount)
  const applyDetailToEditor = useCallback(
    (detail: NoteDetail) => {
      loadedNoteIdRef.current = detail.id;
      dirtyRef.current = false;
      setPreviewRev(null);
      setPreviewDiffMode(false);
      setNote(detail);
      setTitle(detail.title || '');
      setTags(detail.tags || []);
      setSavingState('saved');
      if (editor && !editor.isDestroyed) {
        editor.setEditable(true);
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
    if (dirtyRef.current && loadedNoteIdRef.current && loadedNoteIdRef.current !== noteId && editor && !previewingRef.current) {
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

  // Flush dirty edits when window closes or editor unmounts
  useEffect(() => {
    const flushIfDirty = () => {
      if (dirtyRef.current && loadedNoteIdRef.current && editor && !previewingRef.current) {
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

  // Apply external SSE updates cleanly when not composing, dirty, or previewing
  useEffect(() => {
    if (!sseTick || !lastEvent || lastEvent.entity !== 'note' || lastEvent.id !== noteId) return;
    if (composingRef.current || dirtyRef.current || previewingRef.current) return;
    // Ignore SSE echoes triggered by our own recent save so active typing cursor never jumps
    if (Date.now() - lastLocalSaveAtRef.current < 1500) return;
    void api
      .getNote(noteId)
      .then((fresh) => {
        if (composingRef.current || dirtyRef.current || previewingRef.current) return;
        if (Date.now() - lastLocalSaveAtRef.current < 1500) return;
        setNote(fresh);
        if (fresh.title !== titleRef.current) setTitle(fresh.title || '');
        setTags(fresh.tags || []);
        if (editor && !editor.isDestroyed && fresh.content_json) {
          const incomingJson = JSON.stringify(fresh.content_json);
          const currentJson = JSON.stringify(editor.getJSON());
          if (incomingJson !== currentJson) {
            editor.commands.setContent(fresh.content_json, { emitUpdate: false });
          }
        }
      })
      .catch(() => {});
  }, [api, editor, lastEvent, noteId, sseTick]);

  // Apply Find & Replace options onto ProseMirror plugin
  const applyFindOptions = useCallback(
    (patch: Partial<FindOptions>) => {
      setFindOpts((prev) => {
        const next = { ...prev, ...patch };
        if (editor) {
          const st = updateFindState(editor, next);
          setFindMatchCount(st?.matches.length ?? 0);
          setFindRegexError(st?.regexError ?? null);
          if (st && st.matches.length > 0 && patch.query !== undefined) {
            jumpToFindMatch(editor, 0);
          }
        }
        return next;
      });
    },
    [editor],
  );

  const closeFind = useCallback(() => {
    setFindOpen(false);
    if (editor) {
      updateFindState(editor, { query: '' });
    }
    setFindMatchCount(0);
    setFindRegexError(null);
  }, [editor]);

  const stepFindMatch = useCallback(
    (delta: number) => {
      if (!editor || findMatchCount === 0) return;
      const nextIdx = (findOpts.activeIndex + delta + findMatchCount) % findMatchCount;
      setFindOpts((prev) => ({ ...prev, activeIndex: nextIdx }));
      jumpToFindMatch(editor, nextIdx);
    },
    [editor, findMatchCount, findOpts.activeIndex],
  );

  const handleReplaceOne = useCallback(() => {
    if (!editor) return;
    if (replaceCurrentMatch(editor, replaceQuery)) {
      const st = getFindState(editor);
      setFindMatchCount(st?.matches.length ?? 0);
      setFindOpts((prev) => ({ ...prev, activeIndex: st?.options.activeIndex ?? 0 }));
    }
  }, [editor, replaceQuery]);

  const handleReplaceAll = useCallback(() => {
    if (!editor || !findOpts.query) return;
    const count = replaceAllMatches(editor, replaceQuery);
    const st = getFindState(editor);
    setFindMatchCount(st?.matches.length ?? 0);
    if (count > 0) {
      pushToast({ kind: 'success', message: `Replaced ${count} occurrence${count === 1 ? '' : 's'} (⌘Z to undo)` });
    }
  }, [editor, findOpts.query, pushToast, replaceQuery]);

  const toggleFocusMode = useCallback(() => {
    setFocusMode((prev) => {
      const next = !prev;
      if (next && !prefs.sidebar_collapsed) {
        void updatePrefs({ sidebar_collapsed: true });
      }
      return next;
    });
  }, [prefs.sidebar_collapsed, updatePrefs]);

  // Keyboard shortcuts & native Electron menu commands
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
        if (editor && !previewingRef.current) void persistNow(editor.getJSON(), titleRef.current);
      } else if (mod && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        setFindOpen(true);
        setShowReplace(e.altKey);
      } else if (mod && e.key === '.') {
        e.preventDefault();
        toggleFocusMode();
      } else if (mod && e.key.toLowerCase() === 'k' && editor?.isFocused && !editor.state.selection.empty) {
        e.preventDefault();
        setBubbleLinkOpen(true);
      } else if (mod && e.shiftKey && e.key.toLowerCase() === 'm') {
        e.preventDefault();
        if (editor) {
          const { from, to, empty } = editor.state.selection;
          const quote = empty ? '' : editor.state.doc.textBetween(from, to, ' ').slice(0, 180);
          setDraftCommentAnchor({
            anchorType: quote ? 'inline' : 'page',
            quote: quote || undefined,
            range: empty ? undefined : { from, to },
          });
        }
        setHistoryOpen(false);
        setCommentsOpen(true);
      }
    };
    const onWinCmd = (ev: Event) => {
      const cmd = (ev as CustomEvent<string>).detail;
      if (cmd === 'save' && editor && !previewingRef.current) {
        void persistNow(editor.getJSON(), titleRef.current);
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
      if (cmd === 'save' && editor && !previewingRef.current) void persistNow(editor.getJSON(), titleRef.current);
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
  }, [editor, persistNow, tocOpen, toggleFocusMode]);

  const slashItems = useMemo(
    () =>
      buildSlashCommands({
        lastCodeLang: prefs.last_code_language,
        onCreateEmbeddedCanvas: async () => {
          if (!editor) return;
          try {
            const wb = await api.createWhiteboard({ title: `${titleRef.current || 'Note'} Canvas`, is_embedded: true });
            await refreshWorkspace();
            editor
              .chain()
              .focus()
              .insertContent({
                type: 'moteWhiteboard',
                attrs: { whiteboardId: wb.id, title: wb.title },
              })
              .run();
          } catch (err) {
            pushToast({ kind: 'error', message: `Create canvas failed: ${err instanceof Error ? err.message : String(err)}` });
          }
        },
        onInsertCollection: () => {
          setNewEmbedColName(`${titleRef.current || 'Note'} Table`);
          setCollectionPickerOpen(true);
        },
        onEmbedNote: () => {
          if (!editor) return;
          editor.chain().focus().insertContent('![[').run();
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

  // Parse [[NoteTitle#Heading]] or ![[NoteTitle#Heading]]
  const parsedWikiQuery = useMemo(() => {
    if (!wikiState) return { notePart: '', headingPart: '' };
    const hashIdx = wikiState.query.indexOf('#');
    if (hashIdx >= 0) {
      return {
        notePart: wikiState.query.slice(0, hashIdx).trim(),
        headingPart: wikiState.query.slice(hashIdx + 1).trim(),
      };
    }
    return { notePart: wikiState.query.trim(), headingPart: '' };
  }, [wikiState]);

  const wikiCandidates = useMemo(() => {
    if (!wikiState) return [];
    const q = parsedWikiQuery.notePart.toLowerCase();
    return (workspace?.notes || [])
      .filter((n) => !n.deleted_at && !n.effective_hidden && n.id !== noteId && (!q || (n.title || '').toLowerCase().includes(q)))
      .slice(0, 8);
  }, [noteId, parsedWikiQuery.notePart, wikiState, workspace?.notes]);

  const canCreateWikiTarget = Boolean(
    wikiState &&
      parsedWikiQuery.notePart.length > 0 &&
      !wikiCandidates.some((n) => (n.title || '').toLowerCase() === parsedWikiQuery.notePart.toLowerCase()),
  );
  const totalWikiRows = wikiCandidates.length + (canCreateWikiTarget ? 1 : 0);

  useEffect(() => {
    setWikiSel(0);
  }, [wikiState?.query, totalWikiRows]);

  const insertWikilink = useCallback(
    (targetId: string, label: string, targetHeading = '') => {
      if (!editor || !wikiState) return;
      const { from } = editor.state.selection;
      if (wikiState.embed) {
        editor
          .chain()
          .focus()
          .deleteRange({ from: wikiState.from, to: from })
          .insertContent({
            type: 'moteEmbed',
            attrs: { target: label, targetId, heading: targetHeading },
          })
          .run();
      } else {
        editor
          .chain()
          .focus()
          .deleteRange({ from: wikiState.from, to: from })
          .insertContent({
            type: 'noteLink',
            attrs: { targetId, label, rawTarget: label, heading: targetHeading, trigger: 'wikilink' },
          })
          .insertContent(' ')
          .run();
      }
      setWikiState(null);
    },
    [editor, wikiState],
  );

  const createAndLinkWiki = useCallback(async () => {
    const newTitle = parsedWikiQuery.notePart;
    if (!newTitle) return;
    try {
      const created = await api.createNote({ title: newTitle });
      await refreshWorkspace();
      insertWikilink(created.id, created.title || newTitle, parsedWikiQuery.headingPart);
      pushToast({ kind: 'success', message: `Created and linked "${created.title || newTitle}"` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Create note failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  }, [api, insertWikilink, parsedWikiQuery.headingPart, parsedWikiQuery.notePart, pushToast, refreshWorkspace]);

  // Keyboard navigation for [[Wikilink]] / ![[Embed]] popup
  useEffect(() => {
    if (!wikiState || totalWikiRows === 0) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setWikiSel((i) => (i + 1) % totalWikiRows);
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setWikiSel((i) => (i - 1 + totalWikiRows) % totalWikiRows);
      } else if (e.key === 'Enter') {
        e.preventDefault();
        if (wikiSel < wikiCandidates.length) {
          const chosen = wikiCandidates[wikiSel];
          if (chosen) insertWikilink(chosen.id, chosen.title || 'Untitled', parsedWikiQuery.headingPart);
        } else if (canCreateWikiTarget) {
          void createAndLinkWiki();
        }
      } else if (e.key === 'Escape') {
        e.preventDefault();
        setWikiState(null);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [canCreateWikiTarget, createAndLinkWiki, insertWikilink, parsedWikiQuery.headingPart, totalWikiRows, wikiCandidates, wikiSel, wikiState]);

  const handleSelectDateMention = (opt: DateMentionOption) => {
    if (!editor || !dateMentionState) return;
    const { from } = editor.state.selection;
    editor.chain().focus().deleteRange({ from: dateMentionState.from, to: from }).insertContent(`${opt.resolved} `).run();
    setDateMentionState(null);
  };

  // Workspace tag autocomplete suggestions
  const tagSuggestions = useMemo(() => {
    if (!addingTag) return [];
    const q = tagInput.trim().replace(/^#/, '').toLowerCase();
    return (workspace?.tags || [])
      .filter((t) => !tags.includes(t.label) && (!q || t.label.toLowerCase().includes(q)))
      .slice(0, 6);
  }, [addingTag, tagInput, tags, workspace?.tags]);

  useEffect(() => {
    setTagSel(0);
  }, [tagInput, tagSuggestions.length]);

  const handleAddTag = async (overrideTag?: string) => {
    const clean = (overrideTag ?? tagInput).trim().replace(/^#/, '');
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

  const handleDuplicateNote = async () => {
    if (!editor) return;
    try {
      const created = await api.createNote({
        title: `${title || 'Untitled'} (Copy)`,
        folder_id: note?.folder_id ?? null,
        content_json: editor.getJSON(),
        tags,
      });
      await refreshWorkspace();
      navigate({ kind: 'note', noteId: created.id });
      pushToast({ kind: 'success', message: 'Duplicated note' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Duplicate failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleMoveToFolder = async (folderId: string | null) => {
    try {
      await api.updateNote(noteId, folderId ? { folder_id: folderId } : { clear_folder: true });
      setNote((prev) => (prev ? { ...prev, folder_id: folderId } : prev));
      await refreshWorkspace();
      const targetName = folderId ? activeFolders.find((f) => f.id === folderId)?.name || 'folder' : 'Workspace Root';
      pushToast({ kind: 'success', message: `Moved to ${targetName}` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Move failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleSaveAsTemplate = async () => {
    if (!editor) return;
    try {
      await api.createTemplate({
        name: title.trim() || 'Untitled Template',
        title_pattern: title.trim() || 'Untitled',
        content_json: editor.getJSON(),
        tags,
        scope: 'note',
      });
      await refreshWorkspace();
      pushToast({ kind: 'success', message: 'Saved note as template' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Save template failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleToggleHomeNote = () => {
    const isHome = prefs.home_note_id === noteId;
    void updatePrefs({ home_note_id: isHome ? '' : noteId });
    pushToast({ kind: 'success', message: isHome ? 'Removed as Home Note' : 'Set as Home Note' });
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

  const handleCopyMarkdown = async () => {
    try {
      if (dirtyRef.current && editor) await persistNow(editor.getJSON(), titleRef.current);
      const md = await api.exportNoteMarkdown(noteId);
      await navigator.clipboard.writeText(md);
      pushToast({ kind: 'success', message: 'Markdown copied' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Copy failed: ${err instanceof Error ? err.message : String(err)}` });
    }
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

  const handleExportHTML = async () => {
    try {
      if (dirtyRef.current && editor) await persistNow(editor.getJSON(), titleRef.current);
      const html = await api.exportNoteHtml(noteId, isDark ? 'dark' : 'light');
      if (window.moteDesktop) {
        const saved = await window.moteDesktop.saveFile({
          title: 'Export HTML',
          defaultPath: `${(title || 'note').replace(/[/\\:*?"<>|]/g, '_')}.html`,
          content: html,
          filters: [{ name: 'HTML Document', extensions: ['html'] }],
        });
        if (saved) pushToast({ kind: 'success', message: 'Exported HTML' });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Export HTML failed: ${err instanceof Error ? err.message : String(err)}` });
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

  const handleJumpToCommentThread = (thread: CommentThread) => {
    if (!editor) return;
    // 1. Try finding comment mark with matching threadId
    let foundRange: { from: number; to: number } | null = null;
    editor.state.doc.descendants((node, pos) => {
      if (foundRange) return false;
      if (node.isText) {
        const mark = node.marks.find((m) => m.type.name === 'comment' && m.attrs.threadId === thread.id);
        if (mark) {
          foundRange = { from: pos, to: pos + node.nodeSize };
          return false;
        }
      }
      return true;
    });
    // 2. Fall back to matching quote text
    if (!foundRange && thread.quote_text) {
      const qLower = thread.quote_text.toLowerCase();
      editor.state.doc.descendants((node, pos) => {
        if (foundRange || !node.isTextblock) return !foundRange;
        const idx = node.textContent.toLowerCase().indexOf(qLower);
        if (idx >= 0) {
          foundRange = { from: pos + 1 + idx, to: pos + 1 + idx + thread.quote_text!.length };
          return false;
        }
        return false;
      });
    }
    if (foundRange) {
      const r = foundRange as { from: number; to: number };
      editor.chain().focus().setTextSelection({ from: r.from, to: r.to }).scrollIntoView().run();
    }
  };

  const handleRestorePreviewedRev = async () => {
    if (!previewRev) return;
    try {
      const { backupRevisionId } = await api.restoreRevision(noteId, previewRev.id);
      setPreviewRev(null);
      setPreviewDiffMode(false);
      await loadNote();
      pushToast({
        kind: backupRevisionId ? 'undo' : 'success',
        message: 'Restored revision',
        onUndo: backupRevisionId
          ? async () => {
              await api.restoreRevision(noteId, backupRevisionId);
              await loadNote();
            }
          : undefined,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Restore failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleUploadCover = async (file: File) => {
    try {
      const up = await api.uploadBlob(file, file.name);
      const updated = await api.updateNote(noteId, { cover_blob_hash: up.sha256 });
      setNote(updated);
      setNoteCached(updated);
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Cover upload failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleRemoveCover = async () => {
    try {
      const updated = await api.updateNote(noteId, { cover_blob_hash: '' });
      setNote(updated);
      setNoteCached(updated);
      await refreshWorkspace();
    } catch (err) {
      pushToast({ kind: 'error', message: `Remove cover failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const cyclePageWidth = () => {
    const order: Array<'standard' | 'wide' | 'full'> = ['standard', 'wide', 'full'];
    const next = order[(order.indexOf(noteWidth) + 1) % order.length];
    void updatePrefs({ note_page_widths: { ...(prefs.note_page_widths || {}), [noteId]: next } });
  };

  const previewDiffLines = useMemo(() => {
    if (!previewRev || !previewDiffMode) return [];
    return computeLineDiff(previewRev.plain_text || '', note?.plain_text || '');
  }, [note?.plain_text, previewDiffMode, previewRev]);

  const statusText =
    savingState === 'saving'
      ? 'Saving…'
      : savingState === 'error'
        ? 'Save error'
        : showSavedBriefly
          ? 'Saved'
          : '';

  const noteHeaderLeft = (
    <div className="flex min-w-0 items-center gap-1.5 text-xs text-[var(--mote-muted)]">
      {folderBreadcrumbs.map((f, idx) => (
        <React.Fragment key={f.id}>
          {idx > 0 && <ChevronRight className="h-3 w-3 shrink-0 opacity-50" />}
          <button
            type="button"
            onClick={() => navigate({ kind: 'home', folderId: f.id })}
            className="inline-flex max-w-[130px] items-center gap-1 truncate rounded px-1.5 py-0.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <FolderIcon className="h-3 w-3 shrink-0" />
            <span className="truncate">{f.name}</span>
          </button>
        </React.Fragment>
      ))}
      {folderBreadcrumbs.length > 0 && <ChevronRight className="h-3 w-3 shrink-0 opacity-45" />}
      {useGlobalTopbar && (
        <span className="truncate font-medium text-[var(--mote-fg)]/85">{title || 'Untitled'}</span>
      )}
      {statusText && (
        <span
          className={`shrink-0 text-[11px] transition-opacity ${
            savingState === 'error' ? 'font-medium text-red-500' : 'text-[var(--mote-muted)]/75'
          }`}
        >
          {useGlobalTopbar || folderBreadcrumbs.length > 0 ? `· ${statusText}` : statusText}
        </span>
      )}
      {focusMode && (
        <button
          type="button"
          onClick={toggleFocusMode}
          className="ml-1 shrink-0 rounded-md border border-[var(--mote-border)] px-2 py-0.5 text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          Exit Focus (⌘.)
        </button>
      )}
    </div>
  );

  const noteHeaderActions = (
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
        title="Comments (⌘⇧M)"
        onClick={() => {
          setHistoryOpen(false);
          setCommentsOpen((v) => !v);
        }}
        className={`relative inline-flex items-center gap-1 rounded-lg px-1.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
          commentsOpen ? 'text-[var(--mote-amber)]' : ''
        }`}
      >
        <MessageSquare className="h-4 w-4" />
        {openCommentCount > 0 && (
          <span className="rounded-full bg-[var(--mote-amber-soft)] px-1.5 text-[10px] font-semibold text-[var(--mote-amber)]">
            {openCommentCount}
          </span>
        )}
      </button>
      <button
        type="button"
        title="Pin to desktop floating window"
        onClick={() => void window.moteDesktop?.pinNote(noteId)}
        className="rounded-lg p-1.5 hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        <Pin className="h-4 w-4" />
      </button>

      <NoteDocumentMenu
        note={note}
        noteWidth={noteWidth}
        isHomeNote={prefs.home_note_id === noteId}
        focusMode={focusMode}
        tocOpen={tocOpen}
        folders={activeFolders}
        onSetPageWidth={(w) =>
          void updatePrefs({ note_page_widths: { ...(prefs.note_page_widths || {}), [noteId]: w } })
        }
        onToggleFocusMode={toggleFocusMode}
        onToggleToc={() => setTocOpen((v) => !v)}
        onOpenFind={() => {
          setFindOpen(true);
          setShowReplace(false);
        }}
        onOpenHistory={() => {
          setCommentsOpen(false);
          setHistoryOpen(true);
        }}
        onDuplicate={() => void handleDuplicateNote()}
        onMoveToFolder={(fid) => void handleMoveToFolder(fid)}
        onSaveAsTemplate={() => void handleSaveAsTemplate()}
        onToggleHomeNote={handleToggleHomeNote}
        onCopyDeepLink={() => {
          void navigator.clipboard.writeText(`mote://note/${noteId}`);
          pushToast({ kind: 'success', message: 'Link copied' });
        }}
        onCopyMarkdown={() => void handleCopyMarkdown()}
        onExportMD={() => void handleExportMD()}
        onExportHTML={() => void handleExportHTML()}
        onExportPDF={() => void handleExportPDF()}
        onOpenInfo={() => setDocInfoOpen(true)}
        onToggleHidden={() => void handleToggleHidden()}
        onDelete={() => void handleDeleteNote()}
      />
    </div>
  );

  return (
    <div data-active-note-id={note?.id || ''} className="relative flex h-full min-h-0 flex-1 overflow-hidden">
      {/* Floating Liquid Glass Topbar Capsules for Primary Non-Split Note (1:1 main/topbar.go) */}
      <TopbarLeft enabled={useGlobalTopbar && !compact}>
        <div className="mote-glass-pill inline-flex h-[34px] max-w-[460px] items-center gap-1.5 rounded-full px-3.5">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="shrink-0 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Workspace
          </button>
          <ChevronRight className="h-3 w-3 shrink-0 text-[var(--mote-muted)] opacity-45" />
          {noteHeaderLeft}
        </div>
      </TopbarLeft>
      <TopbarRight enabled={useGlobalTopbar && !compact}>
        <div
          className={`mote-glass-pill inline-flex h-[34px] items-center rounded-full px-1.5 transition-opacity ${
            focusMode ? 'opacity-25 hover:opacity-100' : 'opacity-100'
          }`}
        >
          {noteHeaderActions}
        </div>
      </TopbarRight>

      {/* Main document scroll area (full-bleed beneath floating glass capsules) */}
      <div
        ref={scrollContainerRef}
        data-mote-scroll={scrollTarget}
        className={`relative flex-1 overflow-y-auto px-6 pb-28 md:px-10 ${useGlobalTopbar && !compact ? 'pt-[74px]' : 'pt-5'}`}
      >
        {/* Full-canvas Version History Snapshot Preview Banner */}
        {previewRev && (
          <div className={`mote-glass mote-no-print sticky z-30 mx-auto mb-4 flex max-w-3xl flex-wrap items-center justify-between gap-2 rounded-[18px] border border-[var(--mote-amber)]/45 bg-[var(--mote-amber-soft)] px-3.5 py-2 text-xs ${!compact && useGlobalTopbar ? 'top-[62px]' : 'top-2'}`}>
            <div className="flex items-center gap-2 font-medium">
              <History className="h-4 w-4 text-[var(--mote-amber)]" />
              <span>
                Viewing snapshot from {formatRelativeTime(previewRev.created_at)} · Read-only
              </span>
            </div>
            <div className="flex items-center gap-1.5">
              <button
                type="button"
                onClick={() => setPreviewDiffMode((v) => !v)}
                className="rounded-md border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] px-2.5 py-1 text-[11px] font-medium hover:bg-[var(--mote-accent-soft)] cursor-pointer"
              >
                {previewDiffMode ? 'Rich preview' : 'Diff vs current'}
              </button>
              <button
                type="button"
                onClick={() => {
                  setPreviewRev(null);
                  setPreviewDiffMode(false);
                }}
                className="rounded-md border border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] px-2.5 py-1 text-[11px] font-medium hover:bg-zinc-500/10 cursor-pointer"
              >
                Back to current
              </button>
              <button
                type="button"
                onClick={() => void handleRestorePreviewedRev()}
                className="inline-flex items-center gap-1 rounded-md bg-[var(--mote-accent)] px-2.5 py-1 text-[11px] font-medium text-white hover:opacity-90 cursor-pointer"
              >
                <RotateCcw className="h-3 w-3" />
                Restore
              </button>
            </div>
          </div>
        )}

        {/* Local Pane Header (only shown in Split View when Topbar isn't unified) */}
        {!compact && !useGlobalTopbar && (
          <div
            className={`mote-no-print mx-auto mb-3 flex items-center justify-between gap-2 transition-opacity ${maxWidthClass} ${
              focusMode ? 'opacity-25 hover:opacity-100' : 'opacity-100'
            }`}
          >
            {noteHeaderLeft}
            {noteHeaderActions}
          </div>
        )}

        {/* Find & Replace Floating Bar (with live match highlights, Aa / Ab / .* & single/all replace) */}
        {findOpen && (
          <FindReplaceBar
            options={findOpts}
            matchCount={findMatchCount}
            regexError={findRegexError}
            showReplace={showReplace}
            replaceQuery={replaceQuery}
            topOffset={!compact && useGlobalTopbar}
            onChangeOptions={applyFindOptions}
            onChangeReplace={setReplaceQuery}
            onToggleReplace={() => setShowReplace((v) => !v)}
            onPrev={() => stepFindMatch(-1)}
            onNext={() => stepFindMatch(1)}
            onReplaceOne={handleReplaceOne}
            onReplaceAll={handleReplaceAll}
            onClose={closeFind}
          />
        )}

        {/* Contextual Table & Multi-Column Toolbar */}
        {!previewRev && <TableAndColumnControls editor={editor} />}

        {/* Floating Outline TOC (anchored inside editor pane — never overlaps docked Sidebar) */}
        {tocOpen && headings.length > 0 && (
          <div className={`mote-glass mote-no-print sticky left-3 z-30 float-left mr-4 max-h-[60vh] w-56 overflow-y-auto rounded-[18px] p-2.5 ${!compact && useGlobalTopbar ? 'top-[68px]' : 'top-3'}`}>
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

        {/* Hover Gutter Block Handle (+ / ⠿) & Drag Reorder */}
        {!previewRev && (
          <BlockHandleMenu
            editor={editor}
            noteId={noteId}
            scrollContainerRef={scrollContainerRef}
            onCommentBlock={(blockId, quote) => {
              setDraftCommentAnchor({ anchorType: 'block', blockId, quote });
              setHistoryOpen(false);
              setCommentsOpen(true);
            }}
          />
        )}

        <div className={`mx-auto ${maxWidthClass}`}>
          {/* Optional Cover Banner */}
          {!compact && note?.cover_blob_hash && (
            <div className="group/cover relative mb-5 h-44 w-full overflow-hidden rounded-2xl border border-[var(--mote-border)]">
              <img
                src={api.blobUrl(note.cover_blob_hash)}
                alt=""
                className="h-full w-full object-cover"
              />
              {!previewRev && (
                <div className="mote-no-print absolute right-3 bottom-3 flex items-center gap-1.5 opacity-0 transition-opacity group-hover/cover:opacity-100">
                  <button
                    type="button"
                    onClick={() => coverInputRef.current?.click()}
                    className="mote-glass rounded-lg px-2.5 py-1 text-[11px] font-medium hover:bg-[var(--mote-surface-solid)] cursor-pointer"
                  >
                    Change cover
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleRemoveCover()}
                    className="mote-glass rounded-lg px-2.5 py-1 text-[11px] font-medium text-red-500 hover:bg-[var(--mote-surface-solid)] cursor-pointer"
                  >
                    Remove
                  </button>
                </div>
              )}
            </div>
          )}

          {/* Calm Hover-Only Page Controls Strip above Title (reserved 24px height -> 0pt layout jitter) */}
          {!compact && !previewRev && (
            <div className="group/titlemeta mote-no-print mb-1 flex h-6 items-center gap-2 text-[11px] text-[var(--mote-muted)]">
              <input
                ref={coverInputRef}
                type="file"
                accept="image/*"
                className="hidden"
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  e.target.value = '';
                  if (f) void handleUploadCover(f);
                }}
              />
              <div className="flex items-center gap-1.5 opacity-0 transition-opacity group-hover/titlemeta:opacity-100 focus-within:opacity-100">
                {!note?.cover_blob_hash && (
                  <button
                    type="button"
                    onClick={() => coverInputRef.current?.click()}
                    className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <ImagePlus className="h-3 w-3" /> Add cover
                  </button>
                )}
                <button
                  type="button"
                  onClick={cyclePageWidth}
                  className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 capitalize hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <MoveHorizontal className="h-3 w-3" /> {noteWidth} width
                </button>
                {headings.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setTocOpen((v) => !v)}
                    className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] cursor-pointer ${
                      tocOpen ? 'text-[var(--mote-accent)]' : ''
                    }`}
                  >
                    <ListTree className="h-3 w-3" /> Outline
                  </button>
                )}
              </div>
            </div>
          )}

          {/* Document Title */}
          <input
            ref={titleInputRef}
            readOnly={Boolean(previewRev)}
            value={previewRev ? previewRev.title || '' : title}
            onChange={(e) => {
              if (previewRev) return;
              const v = e.target.value;
              setTitle(v);
              editSeqRef.current++;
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

          {/* Clickable Chromatic Tags Bar + Workspace Tag Autocomplete */}
          {!compact && !previewRev && (
            <div className="mt-2.5 mb-5 flex flex-wrap items-center gap-1.5">
              {tags.map((t) => (
                <span
                  key={t}
                  className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium ${tagColorClass(t)}`}
                >
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'home', tag: t })}
                    title={`Filter workspace by #${t}`}
                    className="inline-flex items-center gap-1 hover:underline cursor-pointer"
                  >
                    <Hash className="h-3 w-3 opacity-70" />
                    {t}
                  </button>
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
                <div className="relative">
                  <input
                    autoFocus
                    value={tagInput}
                    onChange={(e) => setTagInput(e.target.value)}
                    onBlur={() => {
                      setTimeout(() => {
                        setTagInput('');
                        setAddingTag(false);
                      }, 120);
                    }}
                    onKeyDown={(e) => {
                      if (e.key === 'ArrowDown' && tagSuggestions.length > 0) {
                        e.preventDefault();
                        setTagSel((i) => (i + 1) % tagSuggestions.length);
                      } else if (e.key === 'ArrowUp' && tagSuggestions.length > 0) {
                        e.preventDefault();
                        setTagSel((i) => (i - 1 + tagSuggestions.length) % tagSuggestions.length);
                      } else if (e.key === 'Enter') {
                        e.preventDefault();
                        const exact = tagSuggestions[tagSel];
                        if (exact && (!tagInput.trim() || exact.label.toLowerCase() === tagInput.trim().toLowerCase())) {
                          void handleAddTag(exact.label);
                        } else {
                          void handleAddTag();
                        }
                      } else if (e.key === 'Backspace' && !tagInput && tags.length > 0) {
                        e.preventDefault();
                        void handleRemoveTag(tags[tags.length - 1]);
                      } else if (e.key === 'Escape') {
                        e.preventDefault();
                        setTagInput('');
                        setAddingTag(false);
                      }
                    }}
                    placeholder="tag name…"
                    className="w-32 rounded-full border border-[var(--mote-accent)] bg-transparent px-2.5 py-0.5 text-xs outline-none"
                  />
                  {tagSuggestions.length > 0 && (
                    <div className="mote-glass absolute left-0 top-full z-40 mt-1 w-48 rounded-xl p-1 text-xs shadow-xl">
                      {tagSuggestions.map((ts, idx) => (
                        <button
                          key={ts.id}
                          type="button"
                          onMouseDown={(e) => {
                            e.preventDefault();
                            void handleAddTag(ts.label);
                          }}
                          onMouseEnter={() => setTagSel(idx)}
                          className={`flex w-full items-center justify-between rounded-lg px-2 py-1 text-left cursor-pointer ${
                            idx === tagSel ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] font-medium' : 'hover:bg-zinc-500/10'
                          }`}
                        >
                          <span className="truncate">#{ts.label}</span>
                          <span className="text-[10px] text-[var(--mote-muted)]">{ts.count}</span>
                        </button>
                      ))}
                    </div>
                  )}
                </div>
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

          {/* Collection Record Properties (when this Note belongs to a Collection) */}
          {!compact && !previewRev && note?.database_id && (() => {
            const parentCol = workspace?.databases.find((d) => !d.deleted_at && d.id === note.database_id);
            if (!parentCol) return null;
            const colProps = (workspace?.properties || []).filter((p) => !p.deleted_at && p.database_id === parentCol.id);
            return (
              <RecordPropertiesSection
                collection={parentCol}
                record={note}
                props={colProps}
                layout="top"
                onOpenCollection={() => navigate({ kind: 'collection', collectionId: parentCol.id })}
              />
            );
          })()}

          {/* Block Editor Canvas (keep EditorContent persistently mounted for 1-frame note switches) */}
          {previewRev && previewDiffMode ? (
            <div className="rounded-xl border border-[var(--mote-border)] bg-[var(--mote-card)] p-4 font-mono text-xs leading-relaxed">
              {previewDiffLines.length === 0 ? (
                <div className="text-[var(--mote-muted)]">No textual differences vs current note.</div>
              ) : (
                previewDiffLines.map((d, i) => (
                  <div
                    key={i}
                    className={`px-2 py-0.5 ${
                      d.kind === 'add'
                        ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                        : d.kind === 'del'
                          ? 'bg-red-500/15 text-red-700 dark:text-red-300'
                          : 'text-[var(--mote-muted)]'
                    }`}
                  >
                    {d.kind === 'add' ? '+ ' : d.kind === 'del' ? '- ' : '  '}
                    {d.text}
                  </div>
                ))
              )}
            </div>
          ) : loading && !note ? (
            <div className="py-12 text-sm text-[var(--mote-muted)]">Loading document…</div>
          ) : (
            <EditorContent editor={editor} />
          )}

          {/* Backlinks & Unlinked Mentions */}
          {!compact && !previewRev && (backlinks.length > 0 || unlinked.length > 0) && (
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
      {editor && bubblePos && !previewRev && (
        <BubbleFormattingToolbar
          editor={editor}
          position={bubblePos}
          linkOpen={bubbleLinkOpen}
          onSetLinkOpen={setBubbleLinkOpen}
          onCommentSelection={() => {
            const { from, to } = editor.state.selection;
            const quote = editor.state.doc.textBetween(from, to, ' ').slice(0, 180);
            setDraftCommentAnchor({ anchorType: 'inline', quote, range: { from, to } });
            setHistoryOpen(false);
            setCommentsOpen(true);
            setBubblePos(null);
          }}
        />
      )}

      {/* Slash Command Menu */}
      {slashState && !previewRev && (
        <SlashCommandPopup
          query={slashState.query}
          items={slashItems}
          position={slashState.pos}
          onSelect={handleSlashSelect}
          onClose={() => setSlashState(null)}
        />
      )}

      {/* [[Wikilink]] / ![[Embed]] Popup */}
      {wikiState && totalWikiRows > 0 && !previewRev && (
        <div
          style={{
            top: Math.max(52, Math.min(wikiState.pos.top, window.innerHeight - 260)),
            left: Math.max(12, Math.min(wikiState.pos.left, window.innerWidth - 270)),
          }}
          className="mote-glass fixed z-50 max-h-64 w-64 overflow-y-auto rounded-xl p-1.5 shadow-xl"
        >
          <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            {wikiState.embed ? 'Embed Note' : 'Link Note'}
            {parsedWikiQuery.headingPart ? ` · #${parsedWikiQuery.headingPart}` : ''}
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
                insertWikilink(n.id, n.title || 'Untitled', parsedWikiQuery.headingPart);
              }}
              className={`block w-full truncate rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                idx === wikiSel
                  ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'hover:bg-[var(--mote-accent-soft)] hover:text-[var(--mote-accent)]'
              }`}
            >
              {n.title || 'Untitled'}
            </button>
          ))}
          {canCreateWikiTarget && (
            <button
              type="button"
              onMouseEnter={() => setWikiSel(wikiCandidates.length)}
              onMouseDown={(e) => {
                e.preventDefault();
                void createAndLinkWiki();
              }}
              className={`mt-1 flex w-full items-center gap-1.5 rounded-lg border-t border-[var(--mote-border)] px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                wikiSel === wikiCandidates.length
                  ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                  : 'text-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)]'
              }`}
            >
              <FilePlus2 className="h-3.5 w-3.5 shrink-0" />
              <span className="truncate">Create &amp; link “{parsedWikiQuery.notePart}”</span>
            </button>
          )}
        </div>
      )}

      {/* @ Date Mention Popup */}
      {dateMentionState && !previewRev && (
        <DateMentionPopup
          query={dateMentionState.query}
          position={dateMentionState.pos}
          onSelect={handleSelectDateMention}
          onClose={() => setDateMentionState(null)}
        />
      )}

      {/* Collection Picker Modal (for /collection slash command) */}
      {collectionPickerOpen && (
        <div
          className="fixed inset-0 z-[75] flex items-center justify-center bg-black/45 p-4"
          onClick={() => setCollectionPickerOpen(false)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className="mote-glass-sheet w-full max-w-md rounded-[26px] p-5 text-xs"
          >
            <div className="mb-3 flex items-center justify-between">
              <div className="flex items-center gap-2 text-sm font-semibold">
                <Layers className="h-4 w-4 text-[var(--mote-accent)]" />
                Embed Collection
              </div>
              <button
                type="button"
                onClick={() => setCollectionPickerOpen(false)}
                className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            {(() => {
              const existingCols = (workspace?.databases || []).filter((d) => !d.deleted_at && !d.hidden_at);
              return existingCols.length > 0 ? (
                <div className="mb-4">
                  <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                    Existing Collections
                  </div>
                  <div className="max-h-40 space-y-1 overflow-y-auto">
                    {existingCols.map((col) => (
                      <button
                        key={col.id}
                        type="button"
                        onClick={() => {
                          editor
                            ?.chain()
                            .focus()
                            .insertContent({
                              type: 'moteCollection',
                              attrs: { collectionId: col.id, databaseId: col.id, title: col.name },
                            })
                            .run();
                          setCollectionPickerOpen(false);
                        }}
                        className="flex w-full items-center gap-2 rounded-lg border border-[var(--mote-border)] px-3 py-2 text-left hover:border-[var(--mote-accent)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                      >
                        <Layers className="h-3.5 w-3.5 text-indigo-500" />
                        <span className="truncate font-medium">{col.name}</span>
                      </button>
                    ))}
                  </div>
                </div>
              ) : null;
            })()}

            <div className="border-t border-[var(--mote-border)] pt-3">
              <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                Or Create New Collection
              </div>
              <input
                value={newEmbedColName}
                onChange={(e) => setNewEmbedColName(e.target.value)}
                placeholder="Collection name…"
                className="mb-2 w-full rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2.5 py-1.5 text-xs outline-none focus:border-[var(--mote-accent)]"
              />
              <div className="mb-3 grid grid-cols-4 gap-1">
                {(['tasks', 'reading', 'meetings', 'blank'] as const).map((tpl) => (
                  <button
                    key={tpl}
                    type="button"
                    onClick={() => setNewEmbedColTpl(tpl)}
                    className={`rounded-lg border py-1.5 capitalize cursor-pointer ${
                      newEmbedColTpl === tpl
                        ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'border-[var(--mote-border)] hover:bg-zinc-500/8'
                    }`}
                  >
                    {tpl}
                  </button>
                ))}
              </div>
              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  onClick={() => setCollectionPickerOpen(false)}
                  className="rounded-lg px-3 py-1.5 text-[var(--mote-muted)] cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      const created = await api.createCollection({
                        name: newEmbedColName.trim() || 'Untitled Collection',
                        template: newEmbedColTpl === 'blank' ? undefined : newEmbedColTpl,
                      });
                      await refreshWorkspace();
                      editor
                        ?.chain()
                        .focus()
                        .insertContent({
                          type: 'moteCollection',
                          attrs: { collectionId: created.id, databaseId: created.id, title: created.name },
                        })
                        .run();
                      setCollectionPickerOpen(false);
                    } catch (err) {
                      pushToast({ kind: 'error', message: `Create collection failed: ${err instanceof Error ? err.message : String(err)}` });
                    }
                  }}
                  className="rounded-lg bg-[var(--mote-accent)] px-3.5 py-1.5 font-medium text-white cursor-pointer"
                >
                  Create &amp; Embed
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Document Info Modal */}
      {docInfoOpen && note && (
        <DocumentInfoModal
          note={note}
          plainText={editor?.getText() || note.plain_text || ''}
          blockCount={editor?.state.doc.childCount ?? 0}
          onClose={() => setDocInfoOpen(false)}
        />
      )}

      {/* Side-by-Side Margin Comments Drawer */}
      {commentsOpen && !compact && (
        <CommentsDrawer
          noteId={noteId}
          draftAnchor={draftCommentAnchor}
          activeThreadId={activeCommentThreadId}
          onClearDraftAnchor={() => setDraftCommentAnchor(null)}
          onThreadCreated={(created, anchor) => {
            if (editor && anchor?.anchorType === 'inline' && anchor.range && anchor.range.to > anchor.range.from) {
              editor
                .chain()
                .setTextSelection(anchor.range)
                .setMark('comment', { threadId: created.id })
                .run();
              void persistNow(editor.getJSON(), titleRef.current);
            }
          }}
          onJumpToThread={handleJumpToCommentThread}
          onClose={() => {
            setCommentsOpen(false);
            setActiveCommentThreadId(null);
          }}
        />
      )}

      {/* Version History Drawer */}
      {historyOpen && !compact && (
        <HistoryDrawer
          noteId={noteId}
          currentPlainText={note?.plain_text || editor?.getText() || ''}
          previewingRevisionId={previewRev?.id ?? null}
          onPreviewRevision={(rev) => {
            setPreviewRev(rev);
            setPreviewDiffMode(false);
          }}
          onSaveSnapshot={async () => {
            if (editor && !previewingRef.current) await persistNow(editor.getJSON(), titleRef.current, true);
          }}
          onRestored={loadNote}
          onClose={() => {
            setPreviewRev(null);
            setPreviewDiffMode(false);
            setHistoryOpen(false);
          }}
        />
      )}
    </div>
  );
}

import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { EditorContent, useEditor, type Editor, type JSONContent } from '@tiptap/react';
import {
  Blocks,
  ChevronRight,
  Columns2,
  Hash,
  History,
  Inbox,
  List,
  MessageSquare,
  Pin,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Star,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { getWarmNoteRefs, setWarmNoteRefs } from '../state/viewWarmCaches';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { QuickCreateMenu } from '../components/QuickCreateMenu';
import { SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID } from '../types/mote';
import type { BacklinkItem, CommentThread, NoteDetail, RevisionSummary, UnlinkedMention } from '../types/mote';
import { computeLineDiff, formatRelativeTime, modKey, tagColorClass } from '../utils/format';
import { formatShortcutDisplay, matchesShortcutEvent, resolveShortcut } from '../utils/shortcuts';
import { buildFolderChain } from '../utils/workspaceSelectors';
import {
  buildMoteEditorExtensions,
  computeSelectionBubblePosition,
  detectEditorInlineTrigger,
  EMPTY_RICH_DOC,
  handleRichEditorPaste,
  uploadAndInsertEditorFiles,
} from './editorCore';
import {
  getFindState,
  jumpToFindMatch,
  replaceAllMatches,
  replaceCurrentMatch,
  updateFindState,
  type FindOptions,
} from './extensions/findReplace';
import { buildSlashCommands, SlashCommandPopup, type SlashCommandItem } from './SlashMenu';
import { CommentsDrawer, type DraftCommentAnchor } from './CommentsDrawer';
import { HistoryDrawer } from './HistoryDrawer';
import { BlockHandleMenu } from './BlockHandleMenu';
import { TableAndColumnControls } from './TableAndColumnControls';
import {
  BubbleFormattingToolbar,
  DateMentionPopup,
  DocumentInfoModal,
  EmbedCollectionModal,
  FindReplaceBar,
  LinkInspectorPopover,
  NoteDocumentMenu,
  useEditorLinkInspector,
  useWikilinkAutocomplete,
  WikilinkSuggestionPopup,
  type DateMentionOption,
  type WikiTriggerState,
} from './EditorPopovers';
import {
  areRawOutgoingRefsEqual,
  extractDocOutlineAndLinks,
  extractRawOutgoingRefsFromJSON,
  NoteReferencesFooter,
  type DocHeadingItem,
  type RawOutgoingRef,
} from './NoteReferencesFooter';
import { computeSkillBundleFiles, SkillBundleBreadcrumb } from './SkillBundleSwitcher';
import { runNoteExport, type NoteExportKind } from './noteExports';
import { RecordPropertiesSection } from '../views/collections/RecordPropertiesPanel';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';

interface NoteEditorProps {
  noteId: string;
  heading?: string;
  compact?: boolean;
  respectPageWidth?: boolean;
  scrollTarget?: string;
  useGlobalTopbar?: boolean;
  onStatusChange?: (status: { title: string; savingState: 'saved' | 'saving' | 'error' }) => void;
}

export default function NoteEditor({
  noteId,
  heading,
  compact = false,
  respectPageWidth,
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
    openDeepLink,
    toggleSplit,
    splitRoute,
    setCommandPaletteOpen,
    pushToast,
    refreshWorkspace,
    sseTick,
    lastEvent,
    getNoteCached,
    setNoteCached,
  } = useWorkspace();

  const initialCachedNote = getNoteCached(noteId);
  const initialNoteSummary = !initialCachedNote ? workspace?.notes.find((n) => n.id === noteId) : undefined;
  const [note, setNote] = useState<NoteDetail | null>(() => initialCachedNote ?? null);
  const [title, setTitle] = useState(() => initialCachedNote?.title ?? initialNoteSummary?.title ?? '');
  const [tags, setTags] = useState<string[]>(() => initialCachedNote?.tags ?? initialNoteSummary?.tags ?? []);
  const [tagInput, setTagInput] = useState('');
  const [addingTag, setAddingTag] = useState(false);
  const [tagSel, setTagSel] = useState(0);
  const [loading, setLoading] = useState(() => !initialCachedNote);
  const [showDelayedLoading, setShowDelayedLoading] = useState(false);
  const [savingState, setSavingState] = useState<'saved' | 'saving' | 'error'>('saved');
  const [quickCreateOpen, setQuickCreateOpen] = useState(false);
  const coverInputRef = useRef<HTMLInputElement | null>(null);
  const quickCreateRef = useRef<HTMLDivElement | null>(null);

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
  const commentsPresence = useAnimatedPresence(commentsOpen && !compact, 200);
  const historyPresence = useAnimatedPresence(historyOpen && !compact, 200);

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
  const [headings, setHeadings] = useState<DocHeadingItem[]>([]);
  const [rawOutgoingRefs, setRawOutgoingRefs] = useState<RawOutgoingRef[]>(() =>
    extractRawOutgoingRefsFromJSON(initialCachedNote?.content_json as JSONContent | undefined),
  );

  // Slash, Wikilink / Embed, and @ Date Mention menus
  const [slashState, setSlashState] = useState<{ query: string; pos: { top: number; left: number }; from: number } | null>(null);
  const [wikiState, setWikiState] = useState<WikiTriggerState | null>(null);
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
  const hydratedContentForIdRef = useRef<string>(initialCachedNote?.content_json ? initialCachedNote.id : '');
  const prevDisplayedNoteIdRef = useRef<string>(initialCachedNote?.id || '');
  const docStageRef = useRef<HTMLDivElement | null>(null);
  const loadSeqRef = useRef(0);
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!loading || note) {
      setShowDelayedLoading(false);
      return;
    }
    const timer = window.setTimeout(() => setShowDelayedLoading(true), 140);
    return () => window.clearTimeout(timer);
  }, [loading, note]);
  const titleInputRef = useRef<HTMLTextAreaElement | null>(null);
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
  const applyPageWidth = respectPageWidth ?? !compact;
  const maxWidthClass =
    !applyPageWidth || noteWidth === 'full' ? 'max-w-none' : noteWidth === 'wide' ? 'max-w-[960px]' : 'max-w-[740px]';

  // Folder breadcrumbs for current note
  const folderBreadcrumbs = useMemo(
    () => buildFolderChain(note?.folder_id, workspace?.folders),
    [note?.folder_id, workspace?.folders],
  );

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
        }
      } catch (err) {
        if (id === loadedNoteIdRef.current) setSavingState('error');
        pushToast({ kind: 'error', message: `Save failed: ${err instanceof Error ? err.message : String(err)}` });
      }
    },
    [api, pushToast, setNoteCached],
  );

  const editorExtensions = useMemo(
    () =>
      buildMoteEditorExtensions({
        placeholder: 'Write something, type / for commands, [[ to link, or @ for dates…',
        includeDocumentEmbeds: true,
        includeComments: true,
        includeFindReplace: true,
      }),
    [],
  );

  const editorRef = useRef<Editor | null>(null);

  const editor = useEditor({
    content: initialCachedNote?.content_json || undefined,
    extensions: editorExtensions,
    editorProps: {
      attributes: {
        class: compact ? 'mote-prose mote-prose-compact' : 'mote-prose',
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
        return handleRichEditorPaste({
          editor: editorRef.current,
          event,
          api,
          autoLocalizeImages: autoLocalizeRef.current,
          onUploadError: (err) =>
            pushToast({ kind: 'error', message: `Paste upload failed: ${err instanceof Error ? err.message : String(err)}` }),
        });
      },
      handleDrop: (_view, event) => {
        if (previewingRef.current) return true;
        const files = Array.from(event.dataTransfer?.files || []);
        if (files.length === 0) return false;
        event.preventDefault();
        void uploadAndInsertEditorFiles({
          editor: editorRef.current,
          api,
          files,
          onError: (err) =>
            pushToast({ kind: 'error', message: `Upload failed: ${err instanceof Error ? err.message : String(err)}` }),
        });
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

      // Debounce TOC heading + outgoing noteLink walk so rapid typing in 300-block docs stays O(1) per keystroke
      if (headingTimerRef.current) clearTimeout(headingTimerRef.current);
      headingTimerRef.current = setTimeout(() => {
        const { headings: found, outgoingRefs: links } = extractDocOutlineAndLinks(ed.state.doc);
        setHeadings(found);
        setRawOutgoingRefs((prev) => (areRawOutgoingRefsEqual(prev, links) ? prev : links));
      }, 240);

      // Detect `/` slash command, `![[` embed, `[[` wikilink, or `@` date mention trigger
      const trigger = detectEditorInlineTrigger(ed, { fallbackEl: scrollContainerRef.current });
      setSlashState(trigger?.kind === 'slash' ? { query: trigger.query, pos: trigger.pos, from: trigger.from } : null);
      setWikiState(
        trigger?.kind === 'wikilink'
          ? { query: trigger.query, pos: trigger.pos, from: trigger.from, embed: trigger.embed }
          : null,
      );
      setDateMentionState(trigger?.kind === 'date' ? { query: trigger.query, pos: trigger.pos, from: trigger.from } : null);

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
      const pos = computeSelectionBubblePosition(ed, scrollContainerRef.current, 12);
      setBubblePos(pos);
      if (!pos) setBubbleLinkOpen(false);
    },
  });

  editorRef.current = editor;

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
      const switchedFromOtherNote = Boolean(prevDisplayedNoteIdRef.current && prevDisplayedNoteIdRef.current !== detail.id);
      prevDisplayedNoteIdRef.current = detail.id;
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
        const alreadyHydrated = hydratedContentForIdRef.current === detail.id;
        if (alreadyHydrated) {
          hydratedContentForIdRef.current = '';
        } else {
          editor.commands.setContent(detail.content_json || EMPTY_RICH_DOC, {
            emitUpdate: false,
          });
        }
        const { headings: found, outgoingRefs: links } = extractDocOutlineAndLinks(editor.state.doc);
        setHeadings(found);
        setRawOutgoingRefs((prev) => (areRawOutgoingRefsEqual(prev, links) ? prev : links));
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
      if (switchedFromOtherNote && docStageRef.current) {
        const el = docStageRef.current;
        el.classList.remove('mote-doc-in', 'mote-doc-switch');
        void el.offsetWidth;
        el.classList.add('mote-doc-switch');
      }
      if (scrollContainerRef.current && !heading) {
        scrollContainerRef.current.scrollTop = 0;
      }
      setLoading(false);
    },
    [editor, heading],
  );

  const workspaceNotesSig = useMemo(() => {
    const list = workspace?.notes || [];
    let count = 0;
    let maxUpdated = 0;
    for (const n of list) {
      if (n.deleted_at) continue;
      count++;
      if ((n.updated_at || 0) > maxUpdated) maxUpdated = n.updated_at || 0;
    }
    return `${count}:${maxUpdated}`;
  }, [workspace?.notes]);

  const workspaceNotesRef = useRef(workspace?.notes);
  workspaceNotesRef.current = workspace?.notes;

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
      const hadLoadedNote = Boolean(loadedNoteIdRef.current);
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      loadedNoteIdRef.current = '';
      dirtyRef.current = false;
      setNote(null);
      if (editor && !editor.isDestroyed) {
        editor.setEditable(false);
      }
      const summary = workspaceNotesRef.current?.find((n) => n.id === noteId);
      if (summary) {
        setTitle(summary.title || '');
        setTags(summary.tags || []);
      }
      if (!hadLoadedNote) setLoading(true);
      try {
        const detail = await api.getNote(noteId);
        if (seq !== loadSeqRef.current) return;
        setNoteCached(detail);
        applyDetailToEditor(detail);
      } catch (err) {
        if (seq !== loadSeqRef.current) return;
        if (editor && !editor.isDestroyed) {
          editor.setEditable(true);
        }
        pushToast({ kind: 'error', message: `Failed to load note: ${err instanceof Error ? err.message : String(err)}` });
        setLoading(false);
        return;
      }
    }
  }, [api, applyDetailToEditor, editor, getNoteCached, noteId, persistNow, pushToast, setNoteCached]);

  // Cached & 80ms-deferred backlinks/unlinked mentions so getNote never contends and fast navigation cancels cleanly
  useEffect(() => {
    if (compact || !noteId) return;
    const refsKey = `${api.getBaseUrl()}::${noteId}::${workspaceNotesSig}`;
    const cachedRefs = getWarmNoteRefs(refsKey);
    if (cachedRefs) {
      setBacklinks(cachedRefs.backlinks);
      setUnlinked(cachedRefs.unlinked);
      return;
    }
    setBacklinks([]);
    setUnlinked([]);
    let cancelled = false;
    const timer = window.setTimeout(() => {
      void Promise.all([
        api.getBacklinks(noteId).then((r) => r.backlinks || []).catch(() => [] as BacklinkItem[]),
        api.getUnlinkedMentions(noteId).then((r) => r.unlinked_mentions || []).catch(() => [] as UnlinkedMention[]),
      ]).then(([nextBacklinks, nextUnlinked]) => {
        if (cancelled) return;
        setWarmNoteRefs(refsKey, { backlinks: nextBacklinks, unlinked: nextUnlinked });
        setBacklinks(nextBacklinks);
        setUnlinked(nextUnlinked);
      });
    }, 80);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [api, compact, noteId, workspaceNotesSig]);

  useEffect(() => {
    void loadNote();
    return () => {
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      if (headingTimerRef.current) clearTimeout(headingTimerRef.current);
    };
  }, [loadNote]);

  // Flush dirty edits when window hides/closes or editor unmounts
  useEffect(() => {
    const flushIfDirty = () => {
      if (saveTimerRef.current) {
        clearTimeout(saveTimerRef.current);
        saveTimerRef.current = null;
      }
      if (dirtyRef.current && loadedNoteIdRef.current && editor && !previewingRef.current) {
        dirtyRef.current = false;
        void persistNow(editor.getJSON(), titleRef.current, false, loadedNoteIdRef.current);
      }
    };
    const onVis = () => {
      if (document.visibilityState === 'hidden') flushIfDirty();
    };
    window.addEventListener('beforeunload', flushIfDirty);
    document.addEventListener('visibilitychange', onVis);
    const offCmd = window.moteDesktop?.onWindowCommand((cmd) => {
      if (cmd === 'window-hidden') flushIfDirty();
    });
    return () => {
      window.removeEventListener('beforeunload', flushIfDirty);
      document.removeEventListener('visibilitychange', onVis);
      offCmd?.();
      flushIfDirty();
    };
  }, [editor, persistNow]);

  // Flag documentEdited only on a failed save so idle window reclaim never discards unsaved edits
  useEffect(() => {
    if (compact) return;
    void window.moteDesktop?.setDocumentEdited(savingState === 'error');
    return () => {
      void window.moteDesktop?.setDocumentEdited(false);
    };
  }, [compact, savingState]);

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
    setBubblePos(null);
    setBubbleLinkOpen(false);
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
      pushToast({ kind: 'success', message: `Replaced ${count} occurrence${count === 1 ? '' : 's'} (${modKey('CmdOrCtrl+Z')} to undo)` });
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

  // Sync Focus Mode cleanly with AppShell global topbar Exit focus button (1:1 main)
  useEffect(() => {
    if (!useGlobalTopbar || compact) return;
    window.dispatchEvent(new CustomEvent('mote:focus-mode', { detail: focusMode }));
    return () => {
      window.dispatchEvent(new CustomEvent('mote:focus-mode', { detail: false }));
    };
  }, [compact, focusMode, useGlobalTopbar]);

  useEffect(() => {
    const onExit = () => setFocusMode(false);
    window.addEventListener('mote:exit-focus', onExit);
    return () => window.removeEventListener('mote:exit-focus', onExit);
  }, []);

  useEffect(() => {
    if (!quickCreateOpen) return;
    const onDown = (e: MouseEvent) => {
      if (quickCreateRef.current && !quickCreateRef.current.contains(e.target as Node)) setQuickCreateOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [quickCreateOpen]);

  // Resolve live titles for debounced outgoing wiki-link references (zero editor.getJSON() on render)
  const outgoingRefs = useMemo(() => {
    const out: Array<{ noteId: string; title: string; heading?: string }> = [];
    for (const ref of rawOutgoingRefs) {
      if (ref.noteId === noteId) continue;
      const match = workspace?.notes.find((x) => !x.deleted_at && x.id === ref.noteId);
      out.push({
        noteId: ref.noteId,
        title: match?.title || ref.fallbackLabel,
        heading: ref.heading,
      });
    }
    return out;
  }, [noteId, rawOutgoingRefs, workspace?.notes]);

  // Keyboard shortcuts & native Electron menu commands
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && tocOpen) {
        e.preventDefault();
        setTocOpen(false);
        return;
      }
      const sc = prefs.shortcuts;
      const mod = e.metaKey || e.ctrlKey;
      if (matchesShortcutEvent(e, resolveShortcut('save_now', sc))) {
        e.preventDefault();
        if (editor && !previewingRef.current) void persistNow(editor.getJSON(), titleRef.current);
      } else if (matchesShortcutEvent(e, resolveShortcut('find_replace', sc))) {
        e.preventDefault();
        setFindOpen(true);
        setShowReplace(true);
      } else if (matchesShortcutEvent(e, resolveShortcut('find_in_page', sc))) {
        e.preventDefault();
        setFindOpen(true);
        setShowReplace(false);
      } else if (matchesShortcutEvent(e, resolveShortcut('focus_mode', sc))) {
        e.preventDefault();
        toggleFocusMode();
      } else if (mod && e.key.toLowerCase() === 'k' && editor?.isFocused) {
        if (!editor.state.selection.empty) {
          e.preventDefault();
          setBubbleLinkOpen(true);
        } else if (linkInspectorRef.current?.state && !previewingRef.current) {
          e.preventDefault();
          linkInspectorRef.current.startEditing();
        }
      } else if (matchesShortcutEvent(e, resolveShortcut('add_comment', sc))) {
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
  }, [editor, persistNow, prefs.shortcuts, tocOpen, toggleFocusMode]);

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
          setCollectionPickerOpen(true);
        },
        onEmbedNote: () => {
          if (!editor) return;
          editor.chain().focus().insertContent('![[').run();
        },
      }),
    [api, editor, prefs.last_code_language, pushToast, refreshWorkspace],
  );

  const handleSlashSelect = (item: SlashCommandItem) => {
    if (!editor || !slashState) return;
    const { from } = editor.state.selection;
    editor.chain().focus().deleteRange({ from: slashState.from, to: from }).run();
    item.run(editor);
    setSlashState(null);
  };

  const wikiController = useWikilinkAutocomplete({
    editor,
    wikiState,
    setWikiState,
    notes: workspace?.notes || [],
    excludeNoteId: noteId,
    api,
    refreshWorkspace,
    onToast: pushToast,
    enabled: !previewRev,
  });

  const linkInspector = useEditorLinkInspector({
    editor,
    suppressed:
      Boolean(bubblePos) ||
      findOpen ||
      Boolean(slashState) ||
      Boolean(wikiState) ||
      Boolean(dateMentionState),
    openDeepLink,
    onToast: pushToast,
  });
  const linkInspectorRef = useRef(linkInspector);
  linkInspectorRef.current = linkInspector;

  const handleSelectDateMention = (opt: DateMentionOption) => {
    if (!editor || !dateMentionState) return;
    const { from } = editor.state.selection;
    editor.chain().focus().deleteRange({ from: dateMentionState.from, to: from }).insertContent(`${opt.resolved} `).run();
    setDateMentionState(null);
  };

  // Workspace tag autocomplete suggestions (exact & prefix matches prioritized)
  const normalizedTagDraft = tagInput.trim().replace(/^#/, '');
  const tagSuggestions = useMemo(() => {
    if (!addingTag) return [];
    const q = normalizedTagDraft.toLowerCase();
    const matches = (workspace?.tags || []).filter(
      (t) => !tags.includes(t.label) && (!q || t.label.toLowerCase().includes(q)),
    );
    if (q) {
      matches.sort((a, b) => {
        const al = a.label.toLowerCase();
        const bl = b.label.toLowerCase();
        const aScore = al === q ? 0 : al.startsWith(q) ? 1 : 2;
        const bScore = bl === q ? 0 : bl.startsWith(q) ? 1 : 2;
        return aScore - bScore || b.count - a.count;
      });
    }
    return matches.slice(0, 8);
  }, [addingTag, normalizedTagDraft, tags, workspace?.tags]);

  const canCreateTag = useMemo(() => {
    if (!normalizedTagDraft) return false;
    const q = normalizedTagDraft.toLowerCase();
    if (tags.some((t) => t.toLowerCase() === q)) return false;
    return !(workspace?.tags || []).some((t) => t.label.toLowerCase() === q);
  }, [normalizedTagDraft, tags, workspace?.tags]);

  const tagOptionCount = tagSuggestions.length + (canCreateTag ? 1 : 0);

  useEffect(() => {
    setTagSel(canCreateTag ? tagSuggestions.length : 0);
  }, [normalizedTagDraft, tagSuggestions.length, canCreateTag]);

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

  const handleExport = (kind: NoteExportKind) =>
    runNoteExport(kind, {
      noteId,
      title,
      isDark,
      api,
      flushIfDirty: async () => {
        if (dirtyRef.current && editor) await persistNow(editor.getJSON(), titleRef.current);
      },
      pushToast,
    });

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

  const previewDiffLines = useMemo(() => {
    if (!previewRev || !previewDiffMode) return [];
    return computeLineDiff(previewRev.plain_text || '', note?.plain_text || '');
  }, [note?.plain_text, previewDiffMode, previewRev]);

  const isSkillNote = useMemo(
    () => folderBreadcrumbs.some((f) => f.id === SYS_FOLDER_SKILLS_ID),
    [folderBreadcrumbs],
  );
  const skillBundleFolder = useMemo(() => {
    const idx = folderBreadcrumbs.findIndex((f) => f.id === SYS_FOLDER_SKILLS_ID);
    return idx >= 0 && folderBreadcrumbs.length > idx + 1 ? folderBreadcrumbs[idx + 1] : null;
  }, [folderBreadcrumbs]);

  const skillBundleFiles = useMemo(
    () => computeSkillBundleFiles(skillBundleFolder, workspace?.folders, workspace?.notes),
    [skillBundleFolder, workspace?.folders, workspace?.notes],
  );

  const [syncingSkill, setSyncingSkill] = useState(false);

  const handleSyncSkillFromEditor = async () => {
    if (syncingSkill) return;
    setSyncingSkill(true);
    try {
      const res = await api.syncSkills({});
      const synced = res.results.filter((r) => r.status === 'installed' || r.status === 'updated').length;
      const upToDate = res.results.filter((r) => r.status === 'up_to_date').length;
      pushToast({
        kind: 'success',
        message:
          synced > 0
            ? `Synced ${synced} skill target(s) on this device`
            : `All ${upToDate} local skill target(s) up to date`,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Skill sync failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setSyncingSkill(false);
    }
  };

  const parentCollection = useMemo(
    () => (note?.database_id ? workspace?.databases.find((d) => !d.deleted_at && d.id === note.database_id) ?? null : null),
    [note?.database_id, workspace?.databases],
  );

  const noteHeaderLeft = (
    <div className="flex min-w-0 items-center gap-1 text-[12.5px] text-[var(--mote-muted)]">
      {folderBreadcrumbs.map((f, idx) => {
        const isBundleTrigger = skillBundleFolder && f.id === skillBundleFolder.id && skillBundleFiles.length > 0;
        return (
          <React.Fragment key={f.id}>
            {idx > 0 && <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />}
            {isBundleTrigger ? (
              <SkillBundleBreadcrumb
                folder={f}
                files={skillBundleFiles}
                activeNoteId={noteId}
                onNavigate={navigate}
              />
            ) : (
              <button
                type="button"
                onClick={() => {
                  if (f.id === SYS_FOLDER_INBOX_ID) navigate({ kind: 'inbox' });
                  else if (f.id === SYS_FOLDER_SKILLS_ID) navigate({ kind: 'skills' });
                  else navigate({ kind: 'home', folderId: f.id });
                }}
                className="inline-flex max-w-[140px] items-center gap-1 rounded-full px-1.5 py-0.5 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                {f.id === SYS_FOLDER_SKILLS_ID && (
                  <Blocks className="h-[13px] w-[13px] shrink-0 text-[var(--mote-accent)]" />
                )}
                {f.id === SYS_FOLDER_INBOX_ID && (
                  <Inbox className="h-[13px] w-[13px] shrink-0 text-[var(--mote-accent)]" />
                )}
                <span className="truncate">{f.name}</span>
              </button>
            )}
          </React.Fragment>
        );
      })}
      {folderBreadcrumbs.length > 0 && <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />}
      {parentCollection && (
        <>
          <button
            type="button"
            onClick={() => navigate({ kind: 'collection', collectionId: parentCollection.id })}
            className="max-w-[140px] truncate rounded-full px-1.5 py-0.5 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            {parentCollection.name}
          </button>
          <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
        </>
      )}
      {useGlobalTopbar && (
        <span className="truncate px-1 font-semibold text-[var(--mote-fg)]">{title || 'Untitled'}</span>
      )}
      {savingState === 'error' && (
        <span className="shrink-0 text-[11px] font-medium text-[var(--mote-danger)]">· Save failed</span>
      )}
      {!useGlobalTopbar && focusMode && (
        <button
          type="button"
          onClick={toggleFocusMode}
          className="ml-1 shrink-0 rounded-full border border-[var(--mote-border)] px-2.5 py-0.5 text-[11px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
        >
          Exit focus
        </button>
      )}
    </div>
  );

  // Single unified right glass pill (1:1 main/topbar.go: [+?] [Search?] [Sync?] [★] [💬 count] [📌] [Split] [⋯])
  const noteHeaderActions = (
    <div className="flex items-center gap-[4px] text-[var(--mote-fg)]">
      {isSkillNote && (
        <button
          type="button"
          data-testid="editor-skill-sync-btn"
          disabled={syncingSkill}
          title="Sync Skills to this computer's configured AI apps"
          onClick={() => void handleSyncSkillFromEditor()}
          className="mr-1 inline-flex h-[26px] items-center gap-1 rounded-full bg-[var(--mote-accent-soft)] px-2.5 text-[11.5px] font-medium text-[var(--mote-accent)] hover:opacity-85 disabled:opacity-50 cursor-pointer"
        >
          <RefreshCw className={`h-3 w-3 ${syncingSkill ? 'animate-spin' : ''}`} />
          <span>{syncingSkill ? 'Syncing…' : 'Sync'}</span>
        </button>
      )}
      {useGlobalTopbar && prefs.sidebar_collapsed && (
        <>
          <div ref={quickCreateRef} className="relative">
            <button
              type="button"
              title="Create"
              onClick={() => setQuickCreateOpen((v) => !v)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Plus className="h-[15px] w-[15px]" />
            </button>
            {quickCreateOpen && <QuickCreateMenu onClose={() => setQuickCreateOpen(false)} />}
          </div>
          <button
            type="button"
            title="Search"
            onClick={() => setCommandPaletteOpen(true)}
            className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
          >
            <Search className="h-[14.5px] w-[14.5px]" />
          </button>
        </>
      )}
      <button
        type="button"
        title={note?.pinned ? 'Remove from Favorites' : 'Add to Favorites'}
        onClick={() => void handleToggleFavorite()}
        className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
          note?.pinned ? 'text-amber-500' : ''
        }`}
      >
        <Star
          key={note?.pinned ? 'starred' : 'unstarred'}
          className={`h-[15.5px] w-[15.5px] ${note?.pinned ? 'mote-icon-pop' : ''}`}
          fill={note?.pinned ? 'currentColor' : 'none'}
        />
      </button>
      <button
        type="button"
        title={`Comments${formatShortcutDisplay('add_comment', prefs.shortcuts) ? ` (${formatShortcutDisplay('add_comment', prefs.shortcuts)})` : ''}`}
        onClick={() => {
          setHistoryOpen(false);
          setCommentsOpen((v) => !v);
        }}
        className={`inline-flex h-[26px] items-center justify-center gap-1 rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
          openCommentCount > 0 ? 'px-2' : 'w-[26px]'
        } ${commentsOpen ? 'bg-[var(--mote-wash-active)]' : ''}`}
      >
        <MessageSquare className="h-[15.5px] w-[15.5px]" />
        {openCommentCount > 0 && (
          <span className="text-[11.5px] font-medium tabular-nums text-[var(--mote-muted)]">
            {openCommentCount}
          </span>
        )}
      </button>
      <button
        type="button"
        title="Pin to desktop floating window"
        onClick={() => void window.moteDesktop?.pinNote(noteId)}
        className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        <Pin className="h-[15px] w-[15px]" />
      </button>
      {useGlobalTopbar && (
        <button
          type="button"
          title="Toggle Split View"
          onClick={toggleSplit}
          className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
            splitRoute ? 'text-[var(--mote-accent)]' : ''
          }`}
        >
          <Columns2 className="h-[15px] w-[15px]" />
        </button>
      )}

      <NoteDocumentMenu
        note={note}
        noteWidth={noteWidth}
        isHomeNote={prefs.home_note_id === noteId}
        focusMode={focusMode}
        tocOpen={tocOpen}
        hasHeadings={headings.length > 0}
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
          void navigator.clipboard
            .writeText(`mote://note/${noteId}`)
            .then(() => pushToast({ kind: 'success', message: 'Link copied' }))
            .catch(() => pushToast({ kind: 'error', message: 'Could not copy link to clipboard' }));
        }}
        onCopyMarkdown={() => void handleExport('copy-md')}
        onExportMD={() => void handleExport('md')}
        onExportHTML={() => void handleExport('html')}
        onExportPDF={() => void handleExport('pdf')}
        onOpenInfo={() => setDocInfoOpen(true)}
        onOpenGraph={(split) => navigate({ kind: 'graph', focusId: noteId }, { split })}
        onToggleHidden={() => void handleToggleHidden()}
        onDelete={() => void handleDeleteNote()}
      />
    </div>
  );

  return (
    <div data-active-note-id={note?.id || ''} className="relative flex h-full min-h-0 flex-1 overflow-hidden">
      {/* Floating Liquid Glass Topbar Capsules for Primary Non-Split Note (1:1 main/topbar.go) */}
      <TopbarLeft enabled={useGlobalTopbar && !compact}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] max-w-[520px] items-center gap-1 rounded-full px-[12px] text-[12.5px] text-[var(--mote-muted)]">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="shrink-0 rounded-full px-1.5 py-0.5 text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Workspace
          </button>
          <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
          {noteHeaderLeft}
        </div>
      </TopbarLeft>
      <TopbarRight enabled={useGlobalTopbar && !compact}>
        <div className="mote-glass-pill inline-flex h-[34px] items-center rounded-full px-[4px]">
          {noteHeaderActions}
        </div>
      </TopbarRight>

      {/* Left-Edge Floating 34px Circular Outline Pill (1:1 main/find_toc.go) */}
      {!compact && headings.length > 0 && !focusMode && (
        <div
          onMouseEnter={() => setTocOpen(true)}
          onMouseLeave={() => setTocOpen(false)}
          className="mote-no-print absolute top-[82px] left-[12px] z-30"
        >
          <button
            type="button"
            title="Outline"
            onClick={() => setTocOpen((v) => !v)}
            className={`mote-glass-pill inline-flex h-[34px] w-[34px] items-center justify-center rounded-full transition-opacity hover:text-[var(--mote-fg)] cursor-pointer ${
              tocOpen ? 'text-[var(--mote-accent)] opacity-100' : 'text-[var(--mote-muted)] opacity-60 hover:opacity-100'
            }`}
          >
            <List className="h-[15px] w-[15px]" />
          </button>
          <AnimatedOverlay
            open={tocOpen}
            variant="pop-in"
            className="mote-glass-popover mt-1.5 max-h-[60vh] w-[232px] overflow-y-auto rounded-[18px] p-2"
          >
            <div className="border-b border-[var(--mote-border)] px-2 pb-1.5 text-[12px] font-semibold text-[var(--mote-fg)]">
              Outline
            </div>
            <div className="mt-1 space-y-0.5">
              {headings.map((h, idx) => (
                <button
                  key={`${h.pos}-${idx}`}
                  type="button"
                  onClick={() => editor?.chain().focus().setTextSelection(h.pos + 1).scrollIntoView().run()}
                  style={{ paddingLeft: `${(h.level - 1) * 12 + 8}px` }}
                  className="flex h-[32px] w-full items-center truncate rounded-[9px] pr-2 text-left text-[12.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <span className="truncate">{h.text}</span>
                </button>
              ))}
            </div>
          </AnimatedOverlay>
        </div>
      )}

      {/* Main document scroll area (full-bleed beneath floating glass capsules; balanced 42/30 gutter in Side-Peek) */}
      <div
        ref={scrollContainerRef}
        data-mote-scroll={scrollTarget}
        className={`relative flex-1 overflow-y-auto ${
          compact
            ? applyPageWidth
              ? 'pt-[20px] pr-[30px] pb-[28px] pl-[42px] md:px-[48px]'
              : 'pt-[20px] pr-[30px] pb-[28px] pl-[42px]'
            : `px-[48px] pb-28 ${useGlobalTopbar ? 'pt-[96px]' : 'pt-5'}`
        }`}
      >
        {/* Neutral GlassPopover Version History Preview Banner (1:1 main/history_drawer.go) */}
        {previewRev && (
          <div className={`mote-glass mote-pop-in mote-no-print sticky z-30 mx-auto mb-4 flex min-h-[40px] max-w-[740px] flex-wrap items-center justify-between gap-2 rounded-[18px] px-3.5 py-1.5 text-[12.5px] ${!compact && useGlobalTopbar ? 'top-[72px]' : 'top-2'}`}>
            <div className="flex items-center gap-2 font-medium text-[var(--mote-fg)]">
              <History className="h-4 w-4 text-[var(--mote-muted)]" />
              <span>
                Viewing {formatRelativeTime(previewRev.created_at)} · Read-only
              </span>
            </div>
            <div className="flex items-center gap-1.5">
              <button
                type="button"
                onClick={() => setPreviewDiffMode((v) => !v)}
                className="inline-flex h-[28px] items-center gap-1 rounded-full px-3 text-[12px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <Columns2 className="h-3.5 w-3.5" />
                {previewDiffMode ? 'Preview' : 'Diff'}
              </button>
              <button
                type="button"
                onClick={() => {
                  setPreviewRev(null);
                  setPreviewDiffMode(false);
                }}
                className="mote-glass-btn inline-flex h-[28px] items-center rounded-full px-3 text-[12px] font-medium cursor-pointer"
              >
                Back to current
              </button>
              <button
                type="button"
                onClick={() => void handleRestorePreviewedRev()}
                className="mote-glass-accent inline-flex h-[28px] items-center gap-1 rounded-full px-3.5 text-[12px] font-medium cursor-pointer"
              >
                <RotateCcw className="h-3 w-3" />
                Restore this version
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
            <div className="min-w-0">{noteHeaderLeft}</div>
            <div className="mote-glass-pill inline-flex h-[32px] shrink-0 items-center rounded-full px-[4px]">
              {noteHeaderActions}
            </div>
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

        <div
          ref={docStageRef}
          data-page-width={applyPageWidth ? noteWidth : 'compact'}
          onAnimationEnd={(e) => {
            if (e.target === e.currentTarget) {
              e.currentTarget.classList.remove('mote-doc-switch');
            }
          }}
          className={`mx-auto w-full ${maxWidthClass} ${!compact ? 'mote-doc-in' : ''}`}
        >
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
          {/* Optional Cover Banner (only shown when note explicitly has a cover image) */}
          {!compact && note?.cover_blob_hash && (
            <div className="group/cover relative mb-5 h-44 w-full overflow-hidden rounded-[22px] border border-[var(--mote-border)]">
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
                    className="mote-glass rounded-full px-3 py-1 text-[11px] font-medium cursor-pointer"
                  >
                    Change cover
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleRemoveCover()}
                    className="mote-glass rounded-full px-3 py-1 text-[11px] font-medium text-[var(--mote-danger)] cursor-pointer"
                  >
                    Remove
                  </button>
                </div>
              )}
            </div>
          )}

          {/* Document Title (auto-wrapping 34px Bold full page; auto-wrapping 24px Bold in Side-Peek) */}
          {compact ? (
            <textarea
              ref={titleInputRef}
              rows={1}
              readOnly={Boolean(previewRev)}
              value={previewRev ? previewRev.title || '' : title}
              onChange={(e) => {
                if (previewRev) return;
                const v = e.target.value.replace(/\r?\n/g, ' ');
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
              style={{ fieldSizing: 'content' } as React.CSSProperties}
              className="mb-[14px] block w-full resize-none overflow-hidden bg-transparent text-[26px] font-bold leading-[1.25] tracking-[-0.025em] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]/65"
            />
          ) : (
            <textarea
              ref={titleInputRef}
              rows={1}
              readOnly={Boolean(previewRev)}
              value={previewRev ? previewRev.title || '' : title}
              onChange={(e) => {
                if (previewRev) return;
                const v = e.target.value.replace(/\r?\n/g, ' ');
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
              style={{ fieldSizing: 'content' } as React.CSSProperties}
              className="block w-full resize-none overflow-hidden bg-transparent text-[34px] font-bold leading-[1.35] tracking-[-0.02em] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]/65"
            />
          )}

          {/* Clickable Chromatic Tags Bar + Workspace Tag Autocomplete (clean borderless #tag pills; × on hover) */}
          {!compact && !previewRev && (
            <div className="mt-2.5 mb-5 flex flex-wrap items-center gap-1.5">
              {tags.map((t) => (
                <span
                  key={t}
                  className={`group/tag inline-flex h-[22px] items-center gap-[3px] rounded-full border-0 pr-[4px] pl-[8px] text-[11.5px] font-medium ${tagColorClass(t)}`}
                >
                  <button
                    type="button"
                    onClick={() => navigate({ kind: 'home', tag: t })}
                    title={`Filter workspace by #${t}`}
                    className="inline-flex items-center hover:underline cursor-pointer"
                  >
                    #{t}
                  </button>
                  <button
                    type="button"
                    aria-label={`Remove tag ${t}`}
                    onClick={() => void handleRemoveTag(t)}
                    className="inline-flex h-[14px] w-[14px] items-center justify-center rounded-full opacity-0 transition-opacity group-hover/tag:opacity-65 hover:bg-black/10 hover:!opacity-100 dark:hover:bg-white/15 cursor-pointer"
                  >
                    <X className="h-2.5 w-2.5" />
                  </button>
                </span>
              ))}
              {addingTag ? (
                <div className="relative z-40">
                  <div className="mote-field-pill mote-pop-in inline-flex h-[24px] w-[156px] items-center gap-1 px-2.5">
                    <Hash className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
                    <input
                      autoFocus
                      value={tagInput}
                      aria-label="Tag name"
                      onChange={(e) => setTagInput(e.target.value)}
                      onBlur={() => {
                        setTimeout(() => {
                          setTagInput('');
                          setAddingTag(false);
                        }, 120);
                      }}
                      onKeyDown={(e) => {
                        if (e.key === 'ArrowDown' && tagOptionCount > 0) {
                          e.preventDefault();
                          setTagSel((i) => (i + 1) % tagOptionCount);
                        } else if (e.key === 'ArrowUp' && tagOptionCount > 0) {
                          e.preventDefault();
                          setTagSel((i) => (i - 1 + tagOptionCount) % tagOptionCount);
                        } else if (e.key === 'Enter') {
                          e.preventDefault();
                          const picked = tagSuggestions[tagSel];
                          if (picked) {
                            void handleAddTag(picked.label);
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
                      placeholder="Tag name…"
                      className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
                    />
                  </div>
                  {tagOptionCount > 0 && (
                    <div
                      role="listbox"
                      aria-label="Tag suggestions"
                      className="mote-glass-popover mote-pop-in absolute left-0 top-full z-40 mt-1.5 max-h-[248px] w-[236px] overflow-y-auto rounded-[14px] p-1 text-[12.5px]"
                    >
                      {tagSuggestions.map((ts, idx) => (
                        <button
                          key={ts.id}
                          type="button"
                          role="option"
                          aria-selected={idx === tagSel}
                          onMouseDown={(e) => {
                            e.preventDefault();
                            void handleAddTag(ts.label);
                          }}
                          onMouseEnter={() => setTagSel(idx)}
                          className={`flex h-[30px] w-full items-center justify-between gap-2 rounded-[9px] px-2 text-left transition-colors cursor-pointer ${
                            idx === tagSel
                              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] font-medium'
                              : 'text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
                          }`}
                        >
                          <span className="flex min-w-0 items-center gap-1.5">
                            <Hash className={`h-3 w-3 shrink-0 ${idx === tagSel ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'}`} />
                            <span className="truncate">{ts.label}</span>
                          </span>
                          <span
                            className={`shrink-0 rounded-full px-1.5 py-[1px] text-[10.5px] tabular-nums ${
                              idx === tagSel
                                ? 'bg-[var(--mote-accent)]/12 text-[var(--mote-accent)]'
                                : 'bg-[var(--mote-wash)] text-[var(--mote-muted)]'
                            }`}
                          >
                            {ts.count}
                          </span>
                        </button>
                      ))}
                      {canCreateTag && (
                        <button
                          type="button"
                          role="option"
                          aria-selected={tagSel === tagSuggestions.length}
                          onMouseDown={(e) => {
                            e.preventDefault();
                            void handleAddTag(normalizedTagDraft);
                          }}
                          onMouseEnter={() => setTagSel(tagSuggestions.length)}
                          className={`flex h-[30px] w-full items-center gap-1.5 rounded-[9px] px-2 text-left transition-colors cursor-pointer ${
                            tagSuggestions.length > 0 ? 'mt-0.5' : ''
                          } ${
                            tagSel === tagSuggestions.length
                              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] font-medium'
                              : 'text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
                          }`}
                        >
                          <Plus className="h-3 w-3 shrink-0" />
                          <span className="truncate">Create &ldquo;#{normalizedTagDraft}&rdquo;</span>
                        </button>
                      )}
                    </div>
                  )}
                </div>
              ) : (
                <button
                  type="button"
                  onClick={() => setAddingTag(true)}
                  className="inline-flex h-[22px] items-center gap-1 rounded-full px-2 text-[11.5px] font-medium text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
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
            showDelayedLoading ? (
              <div className="mote-fade-in py-12 text-sm text-[var(--mote-muted)]">Loading document…</div>
            ) : (
              <div className="min-h-[240px]" />
            )
          ) : (
            <EditorContent editor={editor} />
          )}

          {/* Frameless 3-Tab Bottom References Section: Backlinks | References | Unlinked */}
          {!compact && !previewRev && (
            <NoteReferencesFooter
              noteId={noteId}
              backlinks={backlinks}
              outgoingRefs={outgoingRefs}
              unlinked={unlinked}
              onNavigate={navigate}
              onLinkMention={async (u) => {
                try {
                  await api.linkMention(noteId, u.source_note_id);
                  pushToast({ kind: 'success', message: `Linked mention from "${u.source_title}"` });
                  void loadNote();
                } catch (err) {
                  pushToast({ kind: 'error', message: `Link failed: ${err instanceof Error ? err.message : String(err)}` });
                }
              }}
            />
          )}
        </div>
      </div>

      {/* Floating Selection Formatting Toolbar (hidden while Find & Replace is open) */}
      {editor && bubblePos && !findOpen && !previewRev && (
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

      {/* Rich Link Preview / Open / Inline Editor Popover */}
      <LinkInspectorPopover controller={linkInspector} />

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
      {!previewRev && <WikilinkSuggestionPopup controller={wikiController} />}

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
      <EmbedCollectionModal
        open={collectionPickerOpen}
        defaultName={`${title || 'Note'} Table`}
        databases={workspace?.databases || []}
        editor={editor}
        api={api}
        refreshWorkspace={refreshWorkspace}
        onToast={pushToast}
        onClose={() => setCollectionPickerOpen(false)}
      />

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
      {commentsPresence.mounted && (
        <CommentsDrawer
          noteId={noteId}
          draftAnchor={draftCommentAnchor}
          activeThreadId={activeCommentThreadId}
          closing={commentsPresence.closing}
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
      {historyPresence.mounted && (
        <HistoryDrawer
          noteId={noteId}
          currentPlainText={note?.plain_text || editor?.getText() || ''}
          previewingRevisionId={previewRev?.id ?? null}
          closing={historyPresence.closing}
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

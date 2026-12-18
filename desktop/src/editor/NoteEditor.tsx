import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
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
  Blocks,
  Check,
  ChevronDown,
  ChevronRight,
  Columns2,
  FilePlus2,
  FileText,
  FolderOpen,
  Hash,
  History,
  Inbox,
  Layers,
  List,
  MessageSquare,
  Pin,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Share2,
  Star,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import {
  clearWarmNoteRefsCache,
  getWarmNoteRefs,
  setWarmNoteRefs,
} from '../state/viewWarmCaches';

export { clearWarmNoteRefsCache };
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { QuickCreateMenu } from '../components/QuickCreateMenu';
import { SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID } from '../types/mote';
import type { BacklinkItem, CommentThread, FolderInfo, NoteDetail, RevisionSummary, UnlinkedMention } from '../types/mote';
import { computeLineDiff, formatRelativeTime, modKey, tagColorClass } from '../utils/format';
import { formatShortcutDisplay, matchesShortcutEvent, resolveShortcut } from '../utils/shortcuts';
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
import { Collapsible } from '../components/Collapsible';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';
import { useGlidingIndicator } from '../hooks/useGlidingIndicator';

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
  const [savingState, setSavingState] = useState<'saved' | 'saving' | 'error'>('saved');
  const [showSavedBriefly, setShowSavedBriefly] = useState(false);
  const [refsTab, setRefsTab] = useState<'backlinks' | 'references' | 'unlinked'>('backlinks');
  const [refsOpen, setRefsOpen] = useState(true);
  const [quickCreateOpen, setQuickCreateOpen] = useState(false);
  const savedFlashTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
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
  const [newEmbedColName, setNewEmbedColName] = useState('');
  const [newEmbedColTpl, setNewEmbedColTpl] = useState<'tasks' | 'reading' | 'meetings' | 'blank'>('tasks');
  const commentsPresence = useAnimatedPresence(commentsOpen && !compact, 200);
  const historyPresence = useAnimatedPresence(historyOpen && !compact, 200);
  const collectionPickerPresence = useAnimatedPresence(collectionPickerOpen, 170);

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
  const maxWidthClass =
    compact ? 'max-w-none' : noteWidth === 'full' ? 'max-w-none' : noteWidth === 'wide' ? 'max-w-[960px]' : 'max-w-[740px]';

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
      const sel = ed.state.selection;
      const { from, to, empty } = sel;
      const isNodeSel = 'node' in sel;
      const selectedText = !empty && !isNodeSel ? ed.state.doc.textBetween(from, to, '').trim() : '';
      if (empty || isNodeSel || !selectedText) {
        setBubblePos(null);
        setBubbleLinkOpen(false);
        return;
      }
      try {
        const start = ed.view.coordsAtPos(from);
        const end = ed.view.coordsAtPos(to);
        const bounds = scrollContainerRef.current?.getBoundingClientRect();
        const minLeft = bounds ? bounds.left + 12 : 16;
        const maxLeft = Math.max(minLeft, (bounds ? bounds.right : window.innerWidth) - 420);
        setBubblePos({
          top: Math.max(54, Math.min(start.top, end.top) - 46),
          left: Math.max(minLeft, Math.min(maxLeft, (start.left + end.left) / 2 - 190)),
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

  // Extract outgoing wiki-link references from live editor doc for 3-tab Backlinks | References | Unlinked footer
  const outgoingRefs = useMemo(() => {
    const seen = new Set<string>();
    const out: Array<{ noteId: string; title: string; heading?: string }> = [];
    const walk = (n: JSONContent | undefined) => {
      if (!n) return;
      if (n.type === 'noteLink' && n.attrs?.noteId && typeof n.attrs.noteId === 'string') {
        const id = n.attrs.noteId;
        if (!seen.has(id) && id !== noteId) {
          seen.add(id);
          const match = workspace?.notes.find((x) => !x.deleted_at && x.id === id);
          out.push({
            noteId: id,
            title: match?.title || String(n.attrs.label || 'Untitled'),
            heading: typeof n.attrs.heading === 'string' ? n.attrs.heading : undefined,
          });
        }
      }
      if (Array.isArray(n.content)) {
        for (const c of n.content) walk(c);
      }
    };
    walk(editor?.getJSON() ?? (note?.content_json as JSONContent | undefined));
    return out;
  }, [editor, note?.content_json, noteId, workspace?.notes]);

  const {
    containerRef: refsTabBarRef,
    registerItem: registerRefsTabBtn,
    indicator: refsTabIndicator,
  } = useGlidingIndicator<'backlinks' | 'references' | 'unlinked'>(
    refsTab,
    [backlinks.length, outgoingRefs.length, unlinked.length, compact, previewRev],
    noteId,
  );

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
      } else if (mod && e.key.toLowerCase() === 'k' && editor?.isFocused && !editor.state.selection.empty) {
        e.preventDefault();
        setBubbleLinkOpen(true);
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

  const isSkillNote = useMemo(
    () => folderBreadcrumbs.some((f) => f.id === SYS_FOLDER_SKILLS_ID),
    [folderBreadcrumbs],
  );
  const skillBundleFolder = useMemo(() => {
    const idx = folderBreadcrumbs.findIndex((f) => f.id === SYS_FOLDER_SKILLS_ID);
    return idx >= 0 && folderBreadcrumbs.length > idx + 1 ? folderBreadcrumbs[idx + 1] : null;
  }, [folderBreadcrumbs]);

  const skillBundleFiles = useMemo(() => {
    if (!skillBundleFolder || !workspace?.notes || !workspace?.folders) {
      return [] as Array<{ id: string; relPath: string; title: string }>;
    }
    const prefixByFolder = new Map<string, string>([[skillBundleFolder.id, '']]);
    let grew = true;
    while (grew) {
      grew = false;
      for (const f of workspace.folders) {
        if (f.deleted_at || !f.parent_id) continue;
        if (prefixByFolder.has(f.parent_id) && !prefixByFolder.has(f.id)) {
          const parentPrefix = prefixByFolder.get(f.parent_id) || '';
          prefixByFolder.set(f.id, `${parentPrefix}${f.name}/`);
          grew = true;
        }
      }
    }
    const list: Array<{ id: string; relPath: string; title: string }> = [];
    for (const n of workspace.notes) {
      if (n.deleted_at || n.database_id || !n.folder_id) continue;
      const prefix = prefixByFolder.get(n.folder_id);
      if (prefix === undefined) continue;
      const name = n.title || 'Untitled';
      list.push({ id: n.id, relPath: `${prefix}${name}`, title: name });
    }
    list.sort((a, b) => {
      const aMain = a.relPath.toLowerCase() === 'skill.md';
      const bMain = b.relPath.toLowerCase() === 'skill.md';
      if (aMain !== bMain) return aMain ? -1 : 1;
      return a.relPath.localeCompare(b.relPath);
    });
    return list;
  }, [skillBundleFolder, workspace?.folders, workspace?.notes]);

  const [bundleMenuPos, setBundleMenuPos] = useState<{ top: number; left: number } | null>(null);
  const bundleMenuRef = useRef<HTMLDivElement | null>(null);
  const bundleTriggerRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    setBundleMenuPos(null);
  }, [noteId]);

  useEffect(() => {
    if (!bundleMenuPos) return;
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node;
      if (bundleMenuRef.current?.contains(t) || bundleTriggerRef.current?.contains(t)) return;
      setBundleMenuPos(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setBundleMenuPos(null);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [bundleMenuPos]);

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
              <button
                ref={bundleTriggerRef}
                type="button"
                data-testid="skill-bundle-switcher"
                title={`Switch files in ${f.name} skill bundle`}
                onClick={(e) => {
                  const rect = e.currentTarget.getBoundingClientRect();
                  setBundleMenuPos((prev) =>
                    prev
                      ? null
                      : {
                          top: rect.bottom + 8,
                          left: Math.max(12, Math.min(rect.left, window.innerWidth - 260)),
                        },
                  );
                }}
                className={`inline-flex max-w-[140px] items-center gap-1 rounded-full px-1.5 py-0.5 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer ${
                  bundleMenuPos ? 'bg-[var(--mote-wash-hover)] text-[var(--mote-fg)]' : ''
                }`}
              >
                <span className="truncate">{f.name}</span>
                <ChevronDown className={`h-3 w-3 shrink-0 opacity-65 transition-transform ${bundleMenuPos ? 'rotate-180' : ''}`} />
              </button>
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
      {bundleMenuPos &&
        skillBundleFolder &&
        createPortal(
          <div
            ref={bundleMenuRef}
            data-testid="skill-bundle-menu"
            style={{ top: bundleMenuPos.top, left: bundleMenuPos.left }}
            className="mote-glass-popover mote-pop-in fixed z-[80] w-[248px] rounded-[16px] p-1.5 text-[12.5px] text-[var(--mote-fg)]"
          >
            <div className="flex items-center justify-between px-2.5 py-1 text-[11px] font-medium text-[var(--mote-muted)]">
              <span className="truncate">{skillBundleFolder.name}</span>
              <span className="shrink-0 tabular-nums">{skillBundleFiles.length} files</span>
            </div>
            <div className="max-h-[240px] space-y-0.5 overflow-y-auto py-0.5">
              {skillBundleFiles.map((bf) => {
                const active = bf.id === noteId;
                return (
                  <button
                    key={bf.id}
                    type="button"
                    onClick={() => {
                      setBundleMenuPos(null);
                      if (!active) navigate({ kind: 'note', noteId: bf.id });
                    }}
                    className={`flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 text-left transition-colors cursor-pointer ${
                      active
                        ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <FileText className="h-3.5 w-3.5 shrink-0 opacity-70" />
                    <span className="min-w-0 flex-1 truncate">{bf.relPath}</span>
                    {active && <Check className="h-3.5 w-3.5 shrink-0" />}
                  </button>
                );
              })}
            </div>
            <div className="mt-1 border-t border-[var(--mote-border)] pt-1">
              <button
                type="button"
                data-testid="skill-bundle-open-folder"
                onClick={() => {
                  setBundleMenuPos(null);
                  navigate({ kind: 'home', folderId: skillBundleFolder.id });
                }}
                className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 text-left text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <FolderOpen className="h-3.5 w-3.5 shrink-0" />
                <span>Open bundle folder</span>
              </button>
            </div>
          </div>,
          document.body,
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
            ? 'pt-[20px] pr-[30px] pb-[28px] pl-[42px]'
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
                className="inline-flex h-[28px] items-center gap-1 rounded-[10px] px-2.5 text-[12px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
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
                className="inline-flex h-[28px] items-center rounded-[10px] border border-[var(--mote-border-strong)] px-2.5 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                Back to current
              </button>
              <button
                type="button"
                onClick={() => void handleRestorePreviewedRev()}
                className="inline-flex h-[28px] items-center gap-1 rounded-[10px] bg-[#171717] px-2.5 text-[12px] font-medium text-white hover:opacity-90 dark:bg-[#e5e5e5] dark:text-[#0a0a0a] cursor-pointer"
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
                <div className="mote-pop-in relative">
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
                    className="mote-field-pill w-32 px-2.5 py-0.5 text-xs"
                  />
                  {tagSuggestions.length > 0 && (
                    <div className="mote-glass-popover mote-pop-in absolute left-0 top-full z-40 mt-1 w-48 rounded-[16px] p-1.5 text-xs">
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

          {/* Frameless 3-Tab Bottom References Section: Backlinks | References | Unlinked (1:1 main/backlinks.go) */}
          {!compact && !previewRev && (backlinks.length > 0 || outgoingRefs.length > 0 || unlinked.length > 0) && (
            <div className="mote-no-print mt-14 border-t border-[var(--mote-border)] pt-2 pb-2">
              <div className="flex h-[40px] items-center justify-between gap-2">
                <div ref={refsTabBarRef} className="relative flex items-center gap-4">
                  {refsTabIndicator && (
                    <span
                      aria-hidden="true"
                      style={{
                        width: `${refsTabIndicator.width}px`,
                        transform: `translate3d(${refsTabIndicator.left}px, 0, 0)`,
                        transition: refsTabIndicator.animate
                          ? 'transform var(--mote-dur-normal) var(--mote-ease-spring), width var(--mote-dur-normal) var(--mote-ease-spring)'
                          : 'none',
                      }}
                      className="pointer-events-none absolute bottom-0 left-0 h-[1.75px] rounded-full bg-[var(--mote-accent)]"
                    />
                  )}
                  {(
                    [
                      ['backlinks', `Backlinks (${backlinks.length})`],
                      ['references', `References (${outgoingRefs.length})`],
                      ['unlinked', `Unlinked (${unlinked.length})`],
                    ] as const
                  ).map(([id, lbl]) => (
                    <button
                      key={id}
                      ref={registerRefsTabBtn(id)}
                      type="button"
                      onClick={() => {
                        setRefsTab(id);
                        setRefsOpen(true);
                      }}
                      className={`relative h-[40px] text-[12.5px] font-medium cursor-pointer ${
                        refsTab === id ? 'text-[var(--mote-fg)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                      }`}
                    >
                      {lbl}
                      {!refsTabIndicator && refsTab === id && (
                        <span className="absolute right-0 bottom-0 left-0 h-[1.75px] rounded-full bg-[var(--mote-accent)]" />
                      )}
                    </button>
                  ))}
                </div>
                <div className="flex items-center gap-1">
                  <button
                    type="button"
                    title="View in Graph"
                    onClick={() => navigate({ kind: 'graph', focusId: noteId })}
                    className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <Share2 className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    title={refsOpen ? 'Collapse references' : 'Expand references'}
                    onClick={() => setRefsOpen((v) => !v)}
                    className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <ChevronDown className={`h-3.5 w-3.5 transition-transform ${refsOpen ? '' : '-rotate-90'}`} />
                  </button>
                </div>
              </div>

              <Collapsible open={refsOpen}>
                <div key={refsTab} className="mote-view-in mt-1 space-y-0.5">
                    {refsTab === 'backlinks' &&
                      (backlinks.length === 0 ? (
                        <div className="py-3 text-[12.5px] text-[var(--mote-muted)]">No backlinks yet.</div>
                      ) : (
                        backlinks.map((bl, idx) => (
                          <button
                            key={`${bl.note_id}-${idx}`}
                            type="button"
                            onClick={(e) =>
                              navigate(
                                { kind: 'note', noteId: bl.note_id, heading: bl.heading || undefined },
                                { split: e.metaKey || e.ctrlKey },
                              )
                            }
                            className="block w-full rounded-[8px] px-2.5 py-2 text-left transition-colors hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                          >
                            <div className="text-[14px] font-medium text-[var(--mote-accent)]">{bl.title || 'Untitled'}</div>
                            {(bl.context || bl.excerpt) && (
                              <p className="mt-0.5 line-clamp-2 text-[12px] text-[var(--mote-muted)]">{bl.context || bl.excerpt}</p>
                            )}
                          </button>
                        ))
                      ))}

                    {refsTab === 'references' &&
                      (outgoingRefs.length === 0 ? (
                        <div className="py-3 text-[12.5px] text-[var(--mote-muted)]">No outgoing links in this note.</div>
                      ) : (
                        outgoingRefs.map((ref) => (
                          <button
                            key={ref.noteId}
                            type="button"
                            onClick={(e) =>
                              navigate(
                                { kind: 'note', noteId: ref.noteId, heading: ref.heading },
                                { split: e.metaKey || e.ctrlKey },
                              )
                            }
                            className="flex h-[30px] w-full items-center rounded-[8px] px-2.5 text-left text-[14px] font-medium text-[var(--mote-accent)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                          >
                            <span className="truncate">{ref.title}</span>
                          </button>
                        ))
                      ))}

                    {refsTab === 'unlinked' &&
                      (unlinked.length === 0 ? (
                        <div className="py-3 text-[12.5px] text-[var(--mote-muted)]">No unlinked mentions found.</div>
                      ) : (
                        unlinked.map((u) => (
                          <div key={u.source_note_id} className="flex items-center justify-between gap-3 rounded-[8px] px-2.5 py-2 transition-colors hover:bg-[var(--mote-wash-hover)]">
                            <div className="min-w-0">
                              <div className="truncate text-[14px] font-medium text-[var(--mote-accent)]">{u.source_title || 'Untitled'}</div>
                              <p className="truncate text-[12px] text-[var(--mote-muted)]">{u.context}</p>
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
                              className="shrink-0 rounded-full border border-[var(--mote-border-strong)] px-2.5 py-0.5 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)] cursor-pointer"
                            >
                              Link
                            </button>
                          </div>
                        ))
                      ))}
                  </div>
              </Collapsible>
            </div>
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
          className="mote-glass mote-pop-in fixed z-50 max-h-64 w-64 overflow-y-auto rounded-[18px] p-1.5 shadow-xl"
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
      {collectionPickerPresence.mounted && (
        <div
          inert={collectionPickerPresence.closing || undefined}
          className={`mote-scrim fixed inset-0 z-[75] flex items-center justify-center p-4 ${
            collectionPickerPresence.closing ? 'mote-scrim-out' : 'mote-fade-in'
          }`}
          onClick={() => setCollectionPickerOpen(false)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className={`mote-glass-sheet w-full max-w-md rounded-[26px] p-5 text-xs ${
              collectionPickerPresence.closing ? 'mote-sheet-out' : 'mote-sheet-in'
            }`}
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
                        className="flex w-full items-center gap-2 rounded-[10px] bg-black/[0.025] px-3 py-2 text-left transition-colors hover:bg-[var(--mote-accent-soft)] dark:bg-white/[0.035] cursor-pointer"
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
                className="mote-field mb-2 w-full px-2.5 py-1.5 text-xs"
              />
              <div className="mb-3 grid grid-cols-4 gap-1">
                {(['tasks', 'reading', 'meetings', 'blank'] as const).map((tpl) => (
                  <button
                    key={tpl}
                    type="button"
                    onClick={() => setNewEmbedColTpl(tpl)}
                    className={`rounded-[9px] border py-1.5 capitalize transition-colors cursor-pointer ${
                      newEmbedColTpl === tpl
                        ? 'border-[var(--mote-accent)]/40 bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'border-transparent bg-black/[0.025] hover:bg-[var(--mote-wash-hover)] dark:bg-white/[0.035]'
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

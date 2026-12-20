import { forwardRef, useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { EditorContent, useEditor, type JSONContent } from '@tiptap/react';
import type { MoteApiClient } from '../../api/client';
import type { NoteSummary } from '../../types/mote';
import { useOptionalWorkspace } from '../../state/useWorkspace';
import {
  buildMoteEditorExtensions,
  computeSelectionBubblePosition,
  detectEditorInlineTrigger,
  EMPTY_RICH_DOC,
  handleRichEditorPaste,
  uploadAndInsertEditorFiles,
} from '../../editor/editorCore';
import { buildSlashCommands, SlashCommandPopup, type SlashCommandItem } from '../../editor/SlashMenu';
import { TableAndColumnControls } from '../../editor/TableAndColumnControls';
import {
  BubbleFormattingToolbar,
  DateMentionPopup,
  LinkInspectorPopover,
  useEditorLinkInspector,
  useWikilinkAutocomplete,
  WikilinkSuggestionPopup,
  type DateMentionOption,
  type WikiTriggerState,
} from '../../editor/EditorPopovers';

export { EMPTY_RICH_DOC };

const INLINE_HASHTAG_RE = /(?:^|[\s(])#([A-Za-z0-9_\u4e00-\u9fa5/-]+)/g;
const NON_EMPTY_NODE_TYPES = new Set([
  'moteImage',
  'moteAttachment',
  'moteEmbed',
  'noteLink',
  'inlineMath',
  'blockMath',
  'table',
  'codeBlock',
  'htmlBlock',
  'horizontalRule',
  'callout',
]);

export function isRichDocEmpty(doc: JSONContent | null | undefined): boolean {
  if (!doc) return true;
  let empty = true;
  const walk = (n: JSONContent) => {
    if (!empty) return;
    if (n.type && NON_EMPTY_NODE_TYPES.has(n.type)) {
      empty = false;
      return;
    }
    if (typeof n.text === 'string' && n.text.trim().length > 0) {
      empty = false;
      return;
    }
    if (Array.isArray(n.content)) {
      for (const child of n.content) walk(child);
    }
  };
  walk(doc);
  return empty;
}

export function extractInlineHashtagsFromDoc(doc: JSONContent | null | undefined): string[] {
  if (!doc) return [];
  const tags: string[] = [];
  const seen = new Set<string>();
  const walk = (n: JSONContent) => {
    if (n.type === 'codeBlock' || n.type === 'htmlBlock' || n.type === 'blockMath' || n.type === 'inlineMath') return;
    if (n.type === 'text' && typeof n.text === 'string') {
      const isCodeMark = Array.isArray(n.marks) && n.marks.some((m) => m.type === 'code' || m.type === 'link');
      if (!isCodeMark) {
        INLINE_HASHTAG_RE.lastIndex = 0;
        for (let m: RegExpExecArray | null; (m = INLINE_HASHTAG_RE.exec(n.text)) !== null; ) {
          const clean = (m[1] || '').trim();
          if (clean && !seen.has(clean)) {
            seen.add(clean);
            tags.push(clean);
          }
        }
      }
      return;
    }
    if (Array.isArray(n.content)) {
      for (const child of n.content) walk(child);
    }
  };
  walk(doc);
  return tags;
}

export function markdownToFallbackDoc(markdown: string): JSONContent {
  const normalized = (markdown || '').replace(/\r\n/g, '\n');
  if (!normalized.trim()) return EMPTY_RICH_DOC;
  const lines = normalized.split('\n');
  const content: JSONContent[] = [];

  for (let i = 0; i < lines.length; ) {
    const raw = lines[i];
    const trimmed = raw.trim();
    if (!trimmed) {
      i++;
      continue;
    }
    const fence = trimmed.match(/^```([A-Za-z0-9_+-]*)\s*$/);
    if (fence) {
      i++;
      const codeLines: string[] = [];
      while (i < lines.length && !lines[i].trim().startsWith('```')) codeLines.push(lines[i++]);
      if (i < lines.length) i++;
      const codeText = codeLines.join('\n');
      content.push({
        type: 'codeBlock',
        attrs: { language: fence[1] || 'plaintext' },
        content: codeText ? [{ type: 'text', text: codeText }] : undefined,
      });
      continue;
    }
    const heading = trimmed.match(/^(#{1,4})\s+(.+)$/);
    if (heading) {
      content.push({
        type: 'heading',
        attrs: { level: heading[1].length },
        content: [{ type: 'text', text: heading[2] }],
      });
      i++;
      continue;
    }
    const todo = raw.match(/^\s*[-*]\s+\[([ xX])\]\s+(.*)$/);
    if (todo) {
      const taskItems: JSONContent[] = [];
      while (i < lines.length) {
        const tm = lines[i].match(/^\s*[-*]\s+\[([ xX])\]\s+(.*)$/);
        if (!tm) break;
        taskItems.push({
          type: 'taskItem',
          attrs: { checked: tm[1].toLowerCase() === 'x' },
          content: [{ type: 'paragraph', content: tm[2] ? [{ type: 'text', text: tm[2] }] : undefined }],
        });
        i++;
      }
      content.push({ type: 'taskList', content: taskItems });
      continue;
    }
    content.push({
      type: 'paragraph',
      content: [{ type: 'text', text: raw }],
    });
    i++;
  }

  return { type: 'doc', content: content.length > 0 ? content : [{ type: 'paragraph' }] };
}

export interface InboxRichEditorHandle {
  focus: () => void;
  clear: () => void;
  getJSON: () => JSONContent;
  getPlainText: () => string;
  isEmpty: () => boolean;
  insertChecklist: () => void;
  insertFiles: (files: File[]) => Promise<void>;
  openSlashMenu: () => void;
}

export interface InboxRichEditorProps {
  initialContent?: JSONContent;
  contentRevision?: number;
  placeholder?: string;
  testId?: string;
  autoFocus?: boolean;
  apiClient?: MoteApiClient;
  workspaceNotes?: NoteSummary[];
  autoLocalizeImages?: boolean;
  onErrorToast?: (message: string) => void;
  onChange?: (doc: JSONContent, empty: boolean) => void;
  onSubmit: () => void;
  onEscape?: () => void;
  onBackspaceAtStart?: () => boolean;
}

export const InboxRichEditor = forwardRef<InboxRichEditorHandle, InboxRichEditorProps>(function InboxRichEditor(
  {
    initialContent,
    contentRevision = 0,
    placeholder = 'Write a thought, type / for blocks, [[ to link, or @ for dates…',
    testId,
    autoFocus = false,
    apiClient,
    workspaceNotes,
    autoLocalizeImages,
    onErrorToast,
    onChange,
    onSubmit,
    onEscape,
    onBackspaceAtStart,
  },
  ref,
) {
  const ws = useOptionalWorkspace();
  const api = apiClient ?? ws!.api;
  const prefs = ws?.prefs;
  const notesPool = workspaceNotes ?? ws?.workspace?.notes ?? [];
  const pushToast = useCallback(
    (toast: { kind: 'error' | 'success' | 'info' | 'undo'; message: string }) => {
      if (ws?.pushToast) {
        ws.pushToast(toast);
      } else if (toast.kind === 'error') {
        onErrorToast?.(toast.message);
      }
    },
    [onErrorToast, ws],
  );
  const refreshWorkspace = useCallback(async () => {
    if (ws?.refreshWorkspace) await ws.refreshWorkspace();
  }, [ws]);
  const containerRef = useRef<HTMLDivElement | null>(null);
  const onSubmitRef = useRef(onSubmit);
  onSubmitRef.current = onSubmit;
  const onEscapeRef = useRef(onEscape);
  onEscapeRef.current = onEscape;
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const onBackspaceRef = useRef(onBackspaceAtStart);
  onBackspaceRef.current = onBackspaceAtStart;
  const autoLocalizeRef = useRef(autoLocalizeImages ?? Boolean(ws?.desktopSettings?.auto_localize_images));
  autoLocalizeRef.current = autoLocalizeImages ?? Boolean(ws?.desktopSettings?.auto_localize_images);

  const [slashState, setSlashState] = useState<{ query: string; pos: { top: number; left: number }; from: number } | null>(null);
  const [wikiState, setWikiState] = useState<WikiTriggerState | null>(null);
  const [dateMentionState, setDateMentionState] = useState<{ query: string; pos: { top: number; left: number }; from: number } | null>(null);
  const [bubblePos, setBubblePos] = useState<{ top: number; left: number } | null>(null);
  const [bubbleLinkOpen, setBubbleLinkOpen] = useState(false);

  const overlayActiveRef = useRef(false);
  overlayActiveRef.current = Boolean(slashState || wikiState || dateMentionState || bubbleLinkOpen);

  const editorRef = useRef<ReturnType<typeof useEditor>>(null);
  const linkInspectorRef = useRef<ReturnType<typeof useEditorLinkInspector> | null>(null);

  const insertUploadedFiles = useCallback(
    async (files: File[]) => {
      await uploadAndInsertEditorFiles({
        editor: editorRef.current,
        api,
        files,
        fallbackImageName: 'inbox-image.png',
        onError: (err) =>
          pushToast({ kind: 'error', message: `Upload failed: ${err instanceof Error ? err.message : String(err)}` }),
      });
    },
    [api, pushToast],
  );

  const extensions = useMemo(() => buildMoteEditorExtensions({ placeholder }), [placeholder]);

  const editor = useEditor({
    immediatelyRender: false,
    content: initialContent ?? EMPTY_RICH_DOC,
    extensions,
    editorProps: {
      attributes: {
        class: 'mote-prose mote-prose-inbox',
        ...(testId ? { 'data-testid': testId } : {}),
      },
      handleKeyDown: (view, event) => {
        const mod = event.metaKey || event.ctrlKey;
        if (mod && (event.key === 'Enter' || event.key.toLowerCase() === 's')) {
          event.preventDefault();
          onSubmitRef.current();
          return true;
        }
        if (mod && event.key.toLowerCase() === 'k') {
          if (!view.state.selection.empty) {
            event.preventDefault();
            setBubbleLinkOpen(true);
            return true;
          }
          if (linkInspectorRef.current?.state) {
            event.preventDefault();
            linkInspectorRef.current.startEditing();
            return true;
          }
        }
        if (event.key === 'Escape') {
          if (overlayActiveRef.current) {
            event.preventDefault();
            setSlashState(null);
            setWikiState(null);
            setDateMentionState(null);
            setBubbleLinkOpen(false);
            return true;
          }
          if (onEscapeRef.current) {
            event.preventDefault();
            onEscapeRef.current();
            return true;
          }
          return false;
        }
        if (event.key === 'Backspace' && onBackspaceRef.current) {
          const { empty, from } = view.state.selection;
          if (empty && from <= 1 && onBackspaceRef.current()) {
            event.preventDefault();
            return true;
          }
        }
        return false;
      },
      handlePaste: (_view, event) =>
        handleRichEditorPaste({
          editor: editorRef.current,
          event,
          api,
          autoLocalizeImages: autoLocalizeRef.current,
          fallbackImageName: 'inbox-image.png',
          onUploadError: (err) =>
            pushToast({ kind: 'error', message: `Upload failed: ${err instanceof Error ? err.message : String(err)}` }),
        }),
      handleDrop: (_view, event) => {
        const files = Array.from(event.dataTransfer?.files || []);
        if (files.length === 0) return false;
        event.preventDefault();
        void insertUploadedFiles(files);
        return true;
      },
    },
    onUpdate: ({ editor: ed }) => {
      const doc = ed.getJSON();
      onChangeRef.current?.(doc, isRichDocEmpty(doc));

      const trigger = detectEditorInlineTrigger(ed, { fallbackEl: containerRef.current });
      setSlashState(trigger?.kind === 'slash' ? { query: trigger.query, pos: trigger.pos, from: trigger.from } : null);
      setWikiState(
        trigger?.kind === 'wikilink'
          ? { query: trigger.query, pos: trigger.pos, from: trigger.from, embed: trigger.embed }
          : null,
      );
      setDateMentionState(trigger?.kind === 'date' ? { query: trigger.query, pos: trigger.pos, from: trigger.from } : null);
    },
    onSelectionUpdate: ({ editor: ed }) => {
      const pos = computeSelectionBubblePosition(ed, containerRef.current, 8);
      setBubblePos(pos);
      if (!pos) setBubbleLinkOpen(false);
    },
  });

  editorRef.current = editor;

  // Apply upgraded initialContent when contentRevision advances (e.g. async full content_json hydration)
  const appliedRevisionRef = useRef(contentRevision);
  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    if (contentRevision !== appliedRevisionRef.current) {
      appliedRevisionRef.current = contentRevision;
      editor.commands.setContent(initialContent ?? EMPTY_RICH_DOC, { emitUpdate: false });
    }
  }, [contentRevision, editor, initialContent]);

  useEffect(() => {
    if (autoFocus && editor && !editor.isDestroyed) {
      window.requestAnimationFrame(() => {
        if (!editor.isDestroyed) editor.commands.focus('end');
      });
    }
  }, [autoFocus, editor]);

  useImperativeHandle(
    ref,
    () => ({
      focus: () => {
        if (editor && !editor.isDestroyed) editor.commands.focus('end');
      },
      clear: () => {
        if (editor && !editor.isDestroyed) {
          editor.commands.setContent(EMPTY_RICH_DOC, { emitUpdate: false });
          setSlashState(null);
          setWikiState(null);
          setDateMentionState(null);
          setBubblePos(null);
          setBubbleLinkOpen(false);
          onChangeRef.current?.(EMPTY_RICH_DOC, true);
        }
      },
      getJSON: () => (editor && !editor.isDestroyed ? editor.getJSON() : EMPTY_RICH_DOC),
      getPlainText: () => (editor && !editor.isDestroyed ? editor.getText({ blockSeparator: '\n' }) : ''),
      isEmpty: () => (editor && !editor.isDestroyed ? isRichDocEmpty(editor.getJSON()) : true),
      insertChecklist: () => {
        if (editor && !editor.isDestroyed) {
          editor.chain().focus().toggleTaskList().run();
        }
      },
      insertFiles: async (files: File[]) => {
        await insertUploadedFiles(files);
      },
      openSlashMenu: () => {
        if (!editor || editor.isDestroyed) return;
        editor.commands.focus();
        const { from } = editor.state.selection;
        const $pos = editor.state.doc.resolve(from);
        const before = $pos.parent.textBetween(0, $pos.parentOffset, undefined, '\ufffc');
        const needsSpace = before.length > 0 && !/\s$/.test(before);
        editor.chain().focus().insertContent(needsSpace ? ' /' : '/').run();
      },
    }),
    [editor, insertUploadedFiles],
  );

  const slashItems = useMemo(
    () =>
      buildSlashCommands({
        lastCodeLang: prefs?.last_code_language || 'typescript',
        onEmbedNote: () => {
          editor?.chain().focus().insertContent('![[').run();
        },
      }),
    [editor, prefs?.last_code_language],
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
    notes: notesPool,
    api,
    refreshWorkspace,
    onToast: pushToast,
  });

  const linkInspector = useEditorLinkInspector({
    editor,
    suppressed:
      Boolean(bubblePos) ||
      Boolean(slashState) ||
      Boolean(wikiState) ||
      Boolean(dateMentionState),
    openDeepLink: ws?.openDeepLink,
    onToast: pushToast,
  });
  linkInspectorRef.current = linkInspector;

  const handleSelectDateMention = (opt: DateMentionOption) => {
    if (!editor || !dateMentionState) return;
    const { from } = editor.state.selection;
    editor.chain().focus().deleteRange({ from: dateMentionState.from, to: from }).insertContent(`${opt.resolved} `).run();
    setDateMentionState(null);
  };

  const overlays = (
    <>
      {editor && bubblePos && (
        <BubbleFormattingToolbar
          editor={editor}
          position={bubblePos}
          linkOpen={bubbleLinkOpen}
          onSetLinkOpen={setBubbleLinkOpen}
        />
      )}

      <LinkInspectorPopover controller={linkInspector} />

      {slashState && (
        <SlashCommandPopup
          query={slashState.query}
          items={slashItems}
          position={slashState.pos}
          onSelect={handleSlashSelect}
          onClose={() => setSlashState(null)}
        />
      )}

      <WikilinkSuggestionPopup controller={wikiController} />

      {dateMentionState && (
        <DateMentionPopup
          query={dateMentionState.query}
          position={dateMentionState.pos}
          onSelect={handleSelectDateMention}
          onClose={() => setDateMentionState(null)}
        />
      )}
    </>
  );

  return (
    <div ref={containerRef} className="relative w-full">
      <TableAndColumnControls editor={editor} />
      <EditorContent editor={editor} />
      {typeof document !== 'undefined' ? createPortal(overlays, document.body) : overlays}
    </div>
  );
});

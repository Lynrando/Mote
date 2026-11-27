import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import Color from '@tiptap/extension-color';
import Highlight from '@tiptap/extension-highlight';
import Link from '@tiptap/extension-link';
import Placeholder from '@tiptap/extension-placeholder';
import TaskItem from '@tiptap/extension-task-item';
import TaskList from '@tiptap/extension-task-list';
import { TextStyle } from '@tiptap/extension-text-style';
import Underline from '@tiptap/extension-underline';
import { EditorContent, useEditor, type JSONContent } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import 'katex/dist/katex.min.css';
import { EditorBubbleMenu } from './components/EditorBubbleMenu';
import { FindReplaceBar } from './components/FindReplaceBar';
import { FloatingToc } from './components/FloatingToc';
import { ImageLightbox, type LightboxState } from './components/ImageLightbox';
import { MobileQuickBar } from './components/MobileQuickBar';
import { ScopedDragHandle } from './components/ScopedDragHandle';
import { TableToolbar } from './components/TableToolbar';
import { Callout } from './extensions/callout';
import { MoteCodeBlock } from './extensions/codeBlock';
import { createColumnExtensions } from './extensions/columns';
import { FindReplace } from './extensions/findReplace';
import { MoteImeGuard, getImeGuardStorage, isEditorComposing } from './extensions/imeGuard';
import { createMathExtensions } from './extensions/math';
import { MediaPasteDrop, uploadAndInsertFiles } from './extensions/mediaPasteDrop';
import { MoteAttachment } from './extensions/moteAttachment';
import { MoteImage } from './extensions/moteImage';
import { createMoteTableExtensions } from './extensions/moteTable';
import { NoteLink, NoteLinkRuntimeContext } from './extensions/noteLink';
import { PasteSanitizer } from './extensions/pasteSanitizer';
import { SlashCommand } from './extensions/slashCommand';
import { createToggleExtensions } from './extensions/toggleHeading';
import { MoteWhiteboard, WhiteboardBlockRuntimeContext } from './extensions/whiteboardBlock';
import { findHeadingByAnchor, scrollToHeadingAtPos } from './headingAnchor';
import { extractEditorProjection } from './projection';
import type { EditorContentChange, NoteEditorProps } from './types';
import './editor.css';

const EMPTY_DOC: JSONContent = {
  type: 'doc',
  content: [{ type: 'paragraph' }],
};

function normalizeDocContent(doc: JSONContent | null | undefined): JSONContent {
  if (!doc || doc.type !== 'doc' || !Array.isArray(doc.content) || doc.content.length === 0) {
    return EMPTY_DOC;
  }
  return doc;
}

const EMIT_DEBOUNCE_MS = 120;

export function NoteEditor({
  noteId,
  initialContent,
  externalContent,
  externalVersion = 0,
  onContentChange,
  onProjectionUpdate,
  onUploadBlob,
  resolveBlobUrl,
  compact = false,
  autoFocus = false,
  readOnly = false,
  disableMobileBar = false,
  placeholder = '开始写作… 输入 / 插入块',
  className = '',
  onSlashCommand,
  templates,
  onApplyTemplate,
  onInsertTemplate,
  onSubmitShortcut,
  onEscape,
  onFocusChange,
  onComposingChange,
  linkableNotes,
  currentFolderId,
  onOpenNoteLink,
  onCreateAndLinkNote,
  scrollToHeading,
  fetchNoteHeadings,
  onFetchExternalImage,
  showToc = true,
  whiteboardsById,
  onCreateWhiteboard,
  onOpenWhiteboardModal,
  onExportWhiteboardSvg,
}: NoteEditorProps) {
  const [focused, setFocused] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [lightbox, setLightbox] = useState<LightboxState | null>(null);
  const [findOpen, setFindOpen] = useState(false);
  const [findShowReplace, setFindShowReplace] = useState(false);
  const [findInitialQuery, setFindInitialQuery] = useState<string | undefined>(undefined);
  const [findFocusSignal, setFindFocusSignal] = useState(0);
  const rootRef = useRef<HTMLDivElement>(null);
  const imageInputRef = useRef<HTMLInputElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const pendingExternalRef = useRef<JSONContent | null>(null);
  const lastAppliedExternalVersionRef = useRef<number>(externalVersion);

  const propsRef = useRef({
    noteId,
    onContentChange,
    onProjectionUpdate,
    onUploadBlob,
    resolveBlobUrl,
    compact,
    readOnly,
    onSlashCommand,
    templates,
    onApplyTemplate,
    onInsertTemplate,
    onSubmitShortcut,
    onEscape,
    onFocusChange,
    onComposingChange,
    linkableNotes,
    currentFolderId,
    onOpenNoteLink,
    onCreateAndLinkNote,
    fetchNoteHeadings,
    onFetchExternalImage,
    onCreateWhiteboard,
    onOpenWhiteboardModal,
  });
  propsRef.current = {
    noteId,
    onContentChange,
    onProjectionUpdate,
    onUploadBlob,
    resolveBlobUrl,
    compact,
    readOnly,
    onSlashCommand,
    templates,
    onApplyTemplate,
    onInsertTemplate,
    onSubmitShortcut,
    onEscape,
    onFocusChange,
    onComposingChange,
    linkableNotes,
    currentFolderId,
    onOpenNoteLink,
    onCreateAndLinkNote,
    fetchNoteHeadings,
    onFetchExternalImage,
    onCreateWhiteboard,
    onOpenWhiteboardModal,
  };

  const noteLinkRuntimeValue = useMemo(
    () => ({
      linkableNotes,
      currentFolderId,
      onOpenNoteLink,
      onCreateAndLinkNote,
      fetchNoteHeadings,
    }),
    [linkableNotes, currentFolderId, onOpenNoteLink, onCreateAndLinkNote, fetchNoteHeadings],
  );

  const whiteboardRuntimeValue = useMemo(
    () => ({
      whiteboardsById,
      onOpenWhiteboardModal,
      onExportWhiteboardSvg,
    }),
    [whiteboardsById, onOpenWhiteboardModal, onExportWhiteboardSvg],
  );

  const showNotice = useCallback((message: string) => {
    setNotice(message);
  }, []);

  useEffect(() => {
    if (!notice) return;
    const timer = setTimeout(() => setNotice(null), 1800);
    return () => clearTimeout(timer);
  }, [notice]);

  const handlePickFile = useCallback((accept: 'image' | 'any') => {
    if (propsRef.current.readOnly) return;
    const input = accept === 'image' ? imageInputRef.current : fileInputRef.current;
    if (!input) return;
    input.value = '';
    input.click();
  }, []);

  const emitTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const dirtyRef = useRef(false);
  const lastContentSigRef = useRef<string>('');
  const editorRef = useRef<ReturnType<typeof useEditor>>(null);

  const emitChangeNow = useCallback((ed: NonNullable<ReturnType<typeof useEditor>>) => {
    if (emitTimerRef.current !== null) {
      clearTimeout(emitTimerRef.current);
      emitTimerRef.current = null;
    }
    dirtyRef.current = false;
    const onChangeCb = propsRef.current.onContentChange;
    const onProjCb = propsRef.current.onProjectionUpdate;
    if (!onChangeCb && !onProjCb) return;

    const json = ed.getJSON();
    const proj = extractEditorProjection(ed.state.doc);
    const sig = JSON.stringify(json);
    if (sig === lastContentSigRef.current) return;
    lastContentSigRef.current = sig;

    const payload: EditorContentChange = {
      ...proj,
      content_json: json,
    };
    onChangeCb?.(payload);
    onProjCb?.(proj);
  }, []);

  const scheduleEmit = useCallback(
    (ed: NonNullable<ReturnType<typeof useEditor>>, composing: boolean) => {
      dirtyRef.current = true;
      if (composing) return;
      if (emitTimerRef.current !== null) {
        clearTimeout(emitTimerRef.current);
      }
      emitTimerRef.current = setTimeout(() => {
        emitTimerRef.current = null;
        if (!ed.isDestroyed) {
          emitChangeNow(ed);
        }
      }, EMIT_DEBOUNCE_MS);
    },
    [emitChangeNow],
  );

  const applyExternalDocSafely = useCallback(
    (ed: NonNullable<ReturnType<typeof useEditor>>, nextDoc: JSONContent) => {
      const normalized = normalizeDocContent(nextDoc);
      const nextSig = JSON.stringify(normalized);
      const currSig = JSON.stringify(ed.getJSON());
      if (nextSig === currSig) return;
      lastContentSigRef.current = nextSig;
      ed.commands.setContent(normalized, { emitUpdate: false });
    },
    [],
  );

  const extensions = useMemo(
    () => [
      StarterKit.configure({
        // Native ProseMirror / Tiptap UndoRedo enabled (no Yjs Collaboration)
        codeBlock: false,
        link: false,
        underline: false,
        heading: {
          levels: [1, 2, 3, 4],
        },
        dropcursor: {
          width: 2,
          color: 'var(--mote-ed-accent, #336df4)',
        },
      }),
      TextStyle,
      Color,
      Underline,
      Link.configure({
        openOnClick: false,
        autolink: true,
        linkOnPaste: true,
        HTMLAttributes: {
          class: 'mote-link',
          rel: 'noopener noreferrer nofollow',
          target: '_blank',
        },
      }),
      Highlight.configure({
        multicolor: true,
      }),
      TaskList.configure({
        HTMLAttributes: {
          class: 'mote-task-list',
        },
      }),
      TaskItem.configure({
        nested: true,
        HTMLAttributes: {
          class: 'mote-task-item',
        },
      }),
      ...createToggleExtensions(),
      ...createColumnExtensions(),
      ...createMathExtensions(),
      FindReplace,
      NoteLink.configure({
        getNoteId: () => propsRef.current.noteId,
        getLinkableNotes: () => propsRef.current.linkableNotes,
        getCurrentFolderId: () => propsRef.current.currentFolderId,
        getOnOpenNoteLink: () => propsRef.current.onOpenNoteLink,
        getOnCreateAndLinkNote: () => propsRef.current.onCreateAndLinkNote,
        getFetchNoteHeadings: () => propsRef.current.fetchNoteHeadings,
      }),
      Callout,
      MoteCodeBlock,
      ...createMoteTableExtensions(),
      MoteImage.configure({
        getResolveBlobUrl: () => propsRef.current.resolveBlobUrl,
        getOnOpenLightbox: () => (info) => setLightbox(info),
      }),
      MoteAttachment.configure({
        getResolveBlobUrl: () => propsRef.current.resolveBlobUrl,
      }),
      MoteWhiteboard,
      Placeholder.configure({
        placeholder: ({ node, pos, editor: ed }) => {
          if (ed.isEmpty && pos === 0) return placeholder;
          if (node.type.name === 'heading') {
            return `标题 ${String(node.attrs.level ?? '')}`;
          }
          if (node.type.name === 'toggleHeadingSummary') {
            const $pos = ed.state.doc.resolve(pos);
            const parent = $pos.parent;
            if (parent.type.name === 'toggleHeading') {
              return `折叠标题 ${String(parent.attrs.level ?? '')}`;
            }
            return '折叠列表';
          }
          if (node.type.name === 'paragraph') {
            const $pos = ed.state.doc.resolve(pos);
            if ($pos.depth === 0) {
              return compact ? '' : "输入 '/' 插入块…";
            }
            if ($pos.parent.type.name === 'toggleHeadingContent' && $pos.parent.childCount === 1) {
              return '输入折叠内容…';
            }
            if ($pos.parent.type.name === 'column' && $pos.parent.childCount === 1) {
              return '输入栏内内容…';
            }
          }
          return '';
        },
        includeChildren: true,
      }),
      MoteImeGuard.configure({
        getOnComposingChange: () => (composing) => {
          propsRef.current.onComposingChange?.(composing);
          const ed = editorRef.current;
          if (!composing && ed && !ed.isDestroyed) {
            if (pendingExternalRef.current) {
              const queued = pendingExternalRef.current;
              pendingExternalRef.current = null;
              applyExternalDocSafely(ed, queued);
            }
            if (dirtyRef.current) {
              scheduleEmit(ed, false);
            }
          }
        },
        getOnSubmitShortcut: () => propsRef.current.onSubmitShortcut,
        getOnEscape: () => propsRef.current.onEscape,
        getOnCopyMarkdown: () => () => showNotice('已复制 Markdown'),
        getIsCompact: () => propsRef.current.compact,
      }),
      MediaPasteDrop.configure({
        getOnUploadBlob: () => propsRef.current.onUploadBlob,
        getOnNotice: () => showNotice,
      }),
      PasteSanitizer.configure({
        getOnFetchExternalImage: () => propsRef.current.onFetchExternalImage,
        getOnNotice: () => showNotice,
      }),
      SlashCommand.configure({
        getNoteId: () => propsRef.current.noteId,
        getOnSlashCommand: () => propsRef.current.onSlashCommand,
        getOnPickFile: () => handlePickFile,
        getTemplates: () => propsRef.current.templates,
        getOnApplyTemplate: () => propsRef.current.onApplyTemplate,
        getOnInsertTemplate: () => propsRef.current.onInsertTemplate,
        getOnCreateWhiteboard: () => propsRef.current.onCreateWhiteboard,
        getOnOpenWhiteboardModal: () => propsRef.current.onOpenWhiteboardModal,
        getOnNotice: () => showNotice,
      }),
    ],
    [placeholder, compact, handlePickFile, showNotice, scheduleEmit, applyExternalDocSafely],
  );

  const initialDoc = useMemo(() => normalizeDocContent(initialContent), [noteId]);

  const editor = useEditor(
    {
      extensions,
      content: initialDoc,
      editable: !readOnly,
      immediatelyRender: true,
      shouldRerenderOnTransaction: false,
      editorProps: {
        attributes: {
          class: `mote-prosemirror ${compact ? 'mote-prosemirror--compact' : 'mote-prosemirror--full'}`,
          spellcheck: 'false',
          'data-note-id': noteId,
        },
      },
      onUpdate: ({ editor: ed }) => {
        scheduleEmit(ed, isEditorComposing(ed));
      },
      onFocus: () => {
        setFocused(true);
        propsRef.current.onFocusChange?.(true);
      },
      onBlur: ({ editor: ed }) => {
        setFocused(false);
        propsRef.current.onFocusChange?.(false);
        if (dirtyRef.current && !isEditorComposing(ed)) {
          emitChangeNow(ed);
        }
      },
    },
    [noteId],
  );

  editorRef.current = editor;

  // Reset tracking when note switches
  useEffect(() => {
    lastContentSigRef.current = JSON.stringify(initialDoc);
    dirtyRef.current = false;
    pendingExternalRef.current = null;
    lastAppliedExternalVersionRef.current = externalVersion;
    setFindOpen(false);
    setFindShowReplace(false);
    setFindInitialQuery(undefined);
  }, [noteId, initialDoc]);

  // Apply external updates (CLI / MCP / QuickNote via SSE) without breaking IME composition
  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    if (externalVersion === lastAppliedExternalVersionRef.current) return;
    lastAppliedExternalVersionRef.current = externalVersion;
    if (!externalContent) return;

    if (isEditorComposing(editor)) {
      pendingExternalRef.current = externalContent;
      return;
    }
    applyExternalDocSafely(editor, externalContent);
  }, [editor, externalContent, externalVersion, applyExternalDocSafely]);

  // Keep editable flag synced without recreating editor
  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    if (editor.isEditable !== !readOnly) {
      editor.setEditable(!readOnly, false);
    }
  }, [editor, readOnly]);

  // Scroll to matching H1-H4 or Toggle Heading (auto-expanding collapsed toggles) with 1.5s pulse
  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    if (!scrollToHeading || !scrollToHeading.trim()) return;

    const match = findHeadingByAnchor(editor.state.doc, scrollToHeading);
    if (!match) return;

    return scrollToHeadingAtPos(editor, match.pos, match.isToggle, scrollToHeading);
  }, [editor, noteId, scrollToHeading]);

  // Honor autoFocus on mount/note switch without stealing focus from other active inputs
  useEffect(() => {
    if (!editor || editor.isDestroyed || !autoFocus || readOnly) return;
    const raf = requestAnimationFrame(() => {
      if (editor.isDestroyed) return;
      const active = typeof document !== 'undefined' ? document.activeElement : null;
      const rootEl = rootRef.current;
      const canFocus =
        active == null ||
        active === document.body ||
        active === document.documentElement ||
        (rootEl != null && rootEl.contains(active));
      if (canFocus) {
        editor.commands.focus('end');
      }
    });
    return () => cancelAnimationFrame(raf);
  }, [editor, autoFocus, readOnly, noteId]);

  // Flush any pending changes on unmount
  useEffect(() => {
    return () => {
      if (emitTimerRef.current !== null) {
        clearTimeout(emitTimerRef.current);
        emitTimerRef.current = null;
      }
      if (dirtyRef.current && editorRef.current && !editorRef.current.isDestroyed) {
        emitChangeNow(editorRef.current);
      }
    };
  }, [emitChangeNow]);

  // Track lightbox modal as active popup so Escape closes lightbox first
  useEffect(() => {
    if (!lightbox || !editor || editor.isDestroyed) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;
    return () => {
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
    };
  }, [lightbox, editor]);

  const openFindBar = useCallback(
    (withReplace: boolean) => {
      const ed = editorRef.current;
      let selectedText: string | undefined;
      if (ed && !ed.isDestroyed && !ed.state.selection.empty) {
        const raw = ed.state.doc.textBetween(ed.state.selection.from, ed.state.selection.to, '\n');
        if (raw && !raw.includes('\n') && raw.length <= 120) {
          selectedText = raw;
        }
      }
      setFindInitialQuery(selectedText);
      setFindOpen(true);
      if (withReplace && !propsRef.current.readOnly) {
        setFindShowReplace(true);
      }
      setFindFocusSignal((n) => n + 1);
    },
    [],
  );

  const handleRootKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLDivElement>) => {
      const ed = editorRef.current;
      if (!ed || ed.isDestroyed || isEditorComposing(ed, e.nativeEvent)) return;

      const isMod = e.metaKey || e.ctrlKey;
      if (!isMod) return;

      const keyLower = e.key.toLowerCase();
      const isF = e.code === 'KeyF' || keyLower === 'f' || e.key === 'ƒ';
      const isH = e.code === 'KeyH' || keyLower === 'h';

      // ⌘F / Ctrl+F -> open Find bar
      if (!e.altKey && !e.shiftKey && isF) {
        e.preventDefault();
        e.stopPropagation();
        openFindBar(false);
        return;
      }

      // ⌘⌥F / Ctrl+H -> open Find & Replace bar
      if ((e.altKey && isF) || (e.ctrlKey && !e.metaKey && !e.altKey && isH)) {
        e.preventDefault();
        e.stopPropagation();
        openFindBar(true);
      }
    },
    [openFindBar],
  );

  const handleFileInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const fileList = e.target.files;
    if (!fileList || fileList.length === 0 || !editor || editor.isDestroyed) return;
    void uploadAndInsertFiles(editor, Array.from(fileList), {
      getOnUploadBlob: () => propsRef.current.onUploadBlob,
      getOnNotice: () => showNotice,
    });
    e.target.value = '';
  };

  return (
    <div
      ref={rootRef}
      className={`mote-editor-root ${compact ? 'mote-editor--compact' : 'mote-editor--full'} ${
        readOnly ? 'mote-editor--readonly' : ''
      } ${focused ? 'is-focused' : ''} ${className}`.trim()}
      data-note-id={noteId}
      data-compact={compact ? 'true' : 'false'}
      onKeyDown={handleRootKeyDown}
    >
      <input
        ref={imageInputRef}
        type="file"
        accept="image/*"
        multiple
        className="mote-sr-only"
        tabIndex={-1}
        aria-hidden="true"
        onChange={handleFileInputChange}
      />
      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="mote-sr-only"
        tabIndex={-1}
        aria-hidden="true"
        onChange={handleFileInputChange}
      />

      {editor && (
        <FindReplaceBar
          editor={editor}
          open={findOpen}
          showReplace={findShowReplace}
          readOnly={readOnly}
          compact={compact}
          initialQuery={findInitialQuery}
          focusSignal={findFocusSignal}
          onToggleReplace={() => setFindShowReplace((v) => !v)}
          onClose={() => {
            setFindOpen(false);
            setFindShowReplace(false);
          }}
          onNotice={showNotice}
        />
      )}

      {editor && !readOnly && <TableToolbar editor={editor} />}

      <div className="mote-editor-surface">
        {editor && !compact && !readOnly && <ScopedDragHandle editor={editor} />}
        {editor && !readOnly && <EditorBubbleMenu editor={editor} />}
        <NoteLinkRuntimeContext.Provider value={noteLinkRuntimeValue}>
          <WhiteboardBlockRuntimeContext.Provider value={whiteboardRuntimeValue}>
            <EditorContent editor={editor} className="mote-editor-content" />
          </WhiteboardBlockRuntimeContext.Provider>
        </NoteLinkRuntimeContext.Provider>
      </div>

      {editor && !compact && showToc && <FloatingToc editor={editor} rootRef={rootRef} />}

      {editor && !disableMobileBar && (
        <MobileQuickBar
          editor={editor}
          noteId={noteId}
          focused={focused}
          readOnly={readOnly}
          onPickImage={() => handlePickFile('image')}
          onSlashCommand={onSlashCommand}
        />
      )}

      <ImageLightbox
        state={lightbox}
        resolveBlobUrl={resolveBlobUrl}
        onClose={() => setLightbox(null)}
      />

      {notice && (
        <div className="mote-editor-toast" role="status" aria-live="polite">
          {notice}
        </div>
      )}
    </div>
  );
}

export default NoteEditor;

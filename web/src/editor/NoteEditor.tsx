import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import Collaboration from '@tiptap/extension-collaboration';
import Highlight from '@tiptap/extension-highlight';
import Link from '@tiptap/extension-link';
import Placeholder from '@tiptap/extension-placeholder';
import TaskItem from '@tiptap/extension-task-item';
import TaskList from '@tiptap/extension-task-list';
import Underline from '@tiptap/extension-underline';
import { EditorContent, useEditor } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import { EditorBubbleMenu } from './components/EditorBubbleMenu';
import { ImageLightbox, type LightboxState } from './components/ImageLightbox';
import { MobileQuickBar } from './components/MobileQuickBar';
import { ScopedDragHandle } from './components/ScopedDragHandle';
import { TableToolbar } from './components/TableToolbar';
import { Callout } from './extensions/callout';
import { MoteCodeBlock } from './extensions/codeBlock';
import { MoteImeGuard, getImeGuardStorage, isEditorComposing } from './extensions/imeGuard';
import { MediaPasteDrop, uploadAndInsertFiles } from './extensions/mediaPasteDrop';
import { MoteAttachment } from './extensions/moteAttachment';
import { MoteImage } from './extensions/moteImage';
import { createMoteTableExtensions } from './extensions/moteTable';
import { SlashCommand } from './extensions/slashCommand';
import { extractEditorProjection } from './projection';
import type { NoteEditorProps } from './types';
import './editor.css';

const PROJECTION_DEBOUNCE_MS = 160;

export function NoteEditor({
  noteId,
  ydoc,
  onProjectionUpdate,
  onUploadBlob,
  resolveBlobUrl,
  remoteUpdateQueue,
  compact = false,
  autoFocus = false,
  readOnly = false,
  placeholder = '开始随手记录…',
  className = '',
  onSlashCommand,
  onSubmitShortcut,
  onEscape,
  onFocusChange,
  onComposingChange,
}: NoteEditorProps) {
  const [focused, setFocused] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [lightbox, setLightbox] = useState<LightboxState | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const imageInputRef = useRef<HTMLInputElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // Latest-props ref so Tiptap extensions never go stale and never force editor recreation
  const propsRef = useRef({
    noteId,
    onProjectionUpdate,
    onUploadBlob,
    resolveBlobUrl,
    remoteUpdateQueue,
    compact,
    readOnly,
    onSlashCommand,
    onSubmitShortcut,
    onEscape,
    onFocusChange,
    onComposingChange,
  });
  propsRef.current = {
    noteId,
    onProjectionUpdate,
    onUploadBlob,
    resolveBlobUrl,
    remoteUpdateQueue,
    compact,
    readOnly,
    onSlashCommand,
    onSubmitShortcut,
    onEscape,
    onFocusChange,
    onComposingChange,
  };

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

  const projectionTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const projectionDirtyRef = useRef(false);
  const lastProjectionKeyRef = useRef<string>('');

  const emitProjectionNow = useCallback((doc: Parameters<typeof extractEditorProjection>[0]) => {
    if (projectionTimerRef.current !== null) {
      clearTimeout(projectionTimerRef.current);
      projectionTimerRef.current = null;
    }
    projectionDirtyRef.current = false;
    const cb = propsRef.current.onProjectionUpdate;
    if (!cb) return;
    const proj = extractEditorProjection(doc);
    const key = `${proj.plain_text}\0${proj.cover_blob_hash}\0${proj.blob_hashes.join(',')}`;
    if (key === lastProjectionKeyRef.current) return;
    lastProjectionKeyRef.current = key;
    cb(proj);
  }, []);

  const scheduleProjectionEmit = useCallback(
    (doc: Parameters<typeof extractEditorProjection>[0], composing: boolean) => {
      projectionDirtyRef.current = true;
      if (composing) return;
      if (projectionTimerRef.current !== null) {
        clearTimeout(projectionTimerRef.current);
      }
      projectionTimerRef.current = setTimeout(() => {
        projectionTimerRef.current = null;
        emitProjectionNow(doc);
      }, PROJECTION_DEBOUNCE_MS);
    },
    [emitProjectionNow],
  );

  const extensions = useMemo(
    () => [
      StarterKit.configure({
        // MUST disable built-in undoRedo so Yjs Collaboration UndoManager isolates per-client undo cleanly
        undoRedo: false,
        // Replaced by MoteCodeBlock (CodeBlockLowlight + NodeView)
        codeBlock: false,
        // Registered explicitly below with full options to avoid duplicate extension warnings
        link: false,
        underline: false,
        heading: {
          levels: [1, 2, 3],
        },
        dropcursor: {
          width: 2,
          color: 'var(--mote-ed-accent, #3b82f6)',
        },
      }),
      // IMPORTANT: NEVER pass `content` to useEditor when Collaboration is active!
      Collaboration.configure({
        document: ydoc,
        field: 'content',
      }),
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
      Placeholder.configure({
        placeholder: ({ node, editor: ed }) => {
          if (ed.isEmpty) return placeholder;
          if (node.type.name === 'heading') {
            return `标题 ${String(node.attrs.level ?? '')}`;
          }
          return compact ? '' : "输入 '/' 插入块…";
        },
        includeChildren: false,
      }),
      MoteImeGuard.configure({
        getRemoteUpdateQueue: () => propsRef.current.remoteUpdateQueue,
        getOnComposingChange: () => (composing) => {
          propsRef.current.onComposingChange?.(composing);
          if (!composing && projectionDirtyRef.current && editorRef.current && !editorRef.current.isDestroyed) {
            scheduleProjectionEmit(editorRef.current.state.doc, false);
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
      SlashCommand.configure({
        getNoteId: () => propsRef.current.noteId,
        getOnSlashCommand: () => propsRef.current.onSlashCommand,
        getOnPickFile: () => handlePickFile,
      }),
    ],
    // Re-create extension instances only when binding to a new note/Y.Doc or layout placeholder changes
    [ydoc, placeholder, compact, handlePickFile, showNotice, scheduleProjectionEmit],
  );

  const editorRef = useRef<ReturnType<typeof useEditor>>(null);

  const editor = useEditor(
    {
      extensions,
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
        scheduleProjectionEmit(ed.state.doc, isEditorComposing(ed));
      },
      onFocus: () => {
        setFocused(true);
        propsRef.current.onFocusChange?.(true);
      },
      onBlur: ({ editor: ed }) => {
        setFocused(false);
        propsRef.current.onFocusChange?.(false);
        if (projectionDirtyRef.current && !isEditorComposing(ed)) {
          emitProjectionNow(ed.state.doc);
        }
      },
    },
    [noteId, ydoc],
  );

  editorRef.current = editor;

  // Reset projection dedup cache when switching notes
  useEffect(() => {
    lastProjectionKeyRef.current = '';
    projectionDirtyRef.current = false;
  }, [noteId, ydoc]);

  // Keep editable flag synced without recreating editor
  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    if (editor.isEditable !== !readOnly) {
      editor.setEditable(!readOnly, false);
    }
  }, [editor, readOnly]);

  // Honor autoFocus upon mount/note switch without stealing focus from other focused inputs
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

  // Flush any pending projection on unmount
  useEffect(() => {
    return () => {
      if (projectionTimerRef.current !== null) {
        clearTimeout(projectionTimerRef.current);
        projectionTimerRef.current = null;
      }
      if (projectionDirtyRef.current && editorRef.current && !editorRef.current.isDestroyed) {
        emitProjectionNow(editorRef.current.state.doc);
      }
    };
  }, [emitProjectionNow]);

  // Track lightbox modal as active popup so Escape closes lightbox instead of firing onEscape
  useEffect(() => {
    if (!lightbox || !editor || editor.isDestroyed) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;
    return () => {
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
    };
  }, [lightbox, editor]);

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
    >
      {/* Hidden native file inputs for Slash menu (/tp, /fj) and Mobile Quick Bar */}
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

      {editor && !readOnly && <TableToolbar editor={editor} />}

      {/* Scoped relative surface: DragHandle mounts inside EditorContent's parent so #7733 never drifts */}
      <div className="mote-editor-surface">
        {editor && !compact && !readOnly && <ScopedDragHandle editor={editor} />}
        {editor && !readOnly && <EditorBubbleMenu editor={editor} />}
        <EditorContent editor={editor} className="mote-editor-content" />
      </div>

      {editor && (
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

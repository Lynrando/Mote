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
import { ImageLightbox, type LightboxState } from './components/ImageLightbox';
import { MobileQuickBar } from './components/MobileQuickBar';
import { ScopedDragHandle } from './components/ScopedDragHandle';
import { TableToolbar } from './components/TableToolbar';
import { Callout } from './extensions/callout';
import { MoteCodeBlock } from './extensions/codeBlock';
import { MoteImeGuard, getImeGuardStorage, isEditorComposing } from './extensions/imeGuard';
import { createMathExtensions } from './extensions/math';
import { MediaPasteDrop, uploadAndInsertFiles } from './extensions/mediaPasteDrop';
import { MoteAttachment } from './extensions/moteAttachment';
import { MoteImage } from './extensions/moteImage';
import { createMoteTableExtensions } from './extensions/moteTable';
import {
  HeadingHighlightPluginKey,
  NoteLink,
  NoteLinkRuntimeContext,
} from './extensions/noteLink';
import { SlashCommand } from './extensions/slashCommand';
import { createToggleExtensions } from './extensions/toggleHeading';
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
const HEADING_HIGHLIGHT_MS = 1500;

function normalizeHeadingAnchor(raw: string): string {
  return raw.replace(/^#+\s*/, '').replace(/\s+/g, ' ').trim().toLowerCase();
}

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
  onSubmitShortcut,
  onEscape,
  onFocusChange,
  onComposingChange,
  linkableNotes,
  currentFolderId,
  onOpenNoteLink,
  onCreateAndLinkNote,
  scrollToHeading,
}: NoteEditorProps) {
  const [focused, setFocused] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [lightbox, setLightbox] = useState<LightboxState | null>(null);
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
    onSubmitShortcut,
    onEscape,
    onFocusChange,
    onComposingChange,
    linkableNotes,
    currentFolderId,
    onOpenNoteLink,
    onCreateAndLinkNote,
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
    onSubmitShortcut,
    onEscape,
    onFocusChange,
    onComposingChange,
    linkableNotes,
    currentFolderId,
    onOpenNoteLink,
    onCreateAndLinkNote,
  };

  const noteLinkRuntimeValue = useMemo(
    () => ({
      linkableNotes,
      currentFolderId,
      onOpenNoteLink,
      onCreateAndLinkNote,
    }),
    [linkableNotes, currentFolderId, onOpenNoteLink, onCreateAndLinkNote],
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
      ...createMathExtensions(),
      NoteLink.configure({
        getNoteId: () => propsRef.current.noteId,
        getLinkableNotes: () => propsRef.current.linkableNotes,
        getCurrentFolderId: () => propsRef.current.currentFolderId,
        getOnOpenNoteLink: () => propsRef.current.onOpenNoteLink,
        getOnCreateAndLinkNote: () => propsRef.current.onCreateAndLinkNote,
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
      SlashCommand.configure({
        getNoteId: () => propsRef.current.noteId,
        getOnSlashCommand: () => propsRef.current.onSlashCommand,
        getOnPickFile: () => handlePickFile,
        getTemplates: () => propsRef.current.templates,
        getOnApplyTemplate: () => propsRef.current.onApplyTemplate,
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

    const wanted = normalizeHeadingAnchor(scrollToHeading);
    if (!wanted) return;

    const { doc } = editor.state;
    let exactMatch: { pos: number; isToggle: boolean } | null = null;
    let slugMatch: { pos: number; isToggle: boolean } | null = null;

    doc.descendants((node, pos) => {
      if (exactMatch) return false;
      if (node.type.name === 'heading') {
        const text = normalizeHeadingAnchor(node.textContent);
        if (text === wanted) {
          exactMatch = { pos, isToggle: false };
          return false;
        }
        if (!slugMatch && text.replace(/\s+/g, '-') === wanted) {
          slugMatch = { pos, isToggle: false };
        }
      } else if (node.type.name === 'toggleHeading') {
        const summary = node.firstChild;
        const text = normalizeHeadingAnchor(summary?.textContent ?? '');
        if (text === wanted) {
          exactMatch = { pos, isToggle: true };
          return false;
        }
        if (!slugMatch && text.replace(/\s+/g, '-') === wanted) {
          slugMatch = { pos, isToggle: true };
        }
      }
      return true;
    });

    const match = (exactMatch ?? slugMatch) as { pos: number; isToggle: boolean } | null;
    if (!match) return;

    // Auto-expand matched toggleHeading and any collapsed toggle ancestors, and apply ProseMirror
    // node decoration for the 1.5s highlight pulse so ProseMirror / Placeholder never strips it.
    const collapsedToggles: Array<{ pos: number; attrs: Record<string, unknown> }> = [];
    const matchedNode = doc.nodeAt(match.pos);
    if (!matchedNode) return;

    if (
      match.isToggle &&
      matchedNode.type.name === 'toggleHeading' &&
      matchedNode.attrs.open === false
    ) {
      collapsedToggles.push({ pos: match.pos, attrs: matchedNode.attrs });
    }

    const $resolved = doc.resolve(match.pos);
    for (let depth = $resolved.depth; depth > 0; depth -= 1) {
      const ancestor = $resolved.node(depth);
      if (
        (ancestor.type.name === 'toggleHeading' || ancestor.type.name === 'toggleBlock') &&
        ancestor.attrs.open === false
      ) {
        collapsedToggles.push({ pos: $resolved.before(depth), attrs: ancestor.attrs });
      }
    }

    const highlightRange =
      match.isToggle && matchedNode.firstChild
        ? { from: match.pos + 1, to: match.pos + 1 + matchedNode.firstChild.nodeSize }
        : { from: match.pos, to: match.pos + matchedNode.nodeSize };

    const tr = editor.state.tr
      .setMeta('addToHistory', false)
      .setMeta(HeadingHighlightPluginKey, highlightRange);
    for (const toggle of collapsedToggles) {
      tr.setNodeMarkup(toggle.pos, undefined, {
        ...toggle.attrs,
        open: true,
      });
    }
    editor.view.dispatch(tr);

    let raf1 = 0;
    let raf2 = 0;
    const highlightTimer = setTimeout(() => {
      if (!editor.isDestroyed) {
        editor.view.dispatch(
          editor.state.tr
            .setMeta('addToHistory', false)
            .setMeta(HeadingHighlightPluginKey, null),
        );
      }
    }, HEADING_HIGHLIGHT_MS);

    const resolveTargetElement = (): HTMLElement | null => {
      if (editor.isDestroyed) return null;

      if (!match.isToggle) {
        const rawDom = editor.view.nodeDOM(match.pos);
        if (rawDom instanceof HTMLElement && /^H[1-4]$/.test(rawDom.tagName)) {
          return rawDom;
        }
        try {
          const domAt = editor.view.domAtPos(
            Math.min(match.pos + 1, editor.state.doc.content.size),
          );
          const baseNode = domAt.node;
          if (baseNode instanceof HTMLElement) {
            const child = baseNode.childNodes[domAt.offset];
            if (child instanceof HTMLElement && /^H[1-4]$/.test(child.tagName)) {
              return child;
            }
          }
          const baseEl = baseNode instanceof HTMLElement ? baseNode : baseNode.parentElement;
          const headingEl = baseEl?.closest<HTMLElement>('h1, h2, h3, h4');
          if (headingEl) return headingEl;
        } catch {
          // Fall through to DOM query fallback
        }
        const headings = editor.view.dom.querySelectorAll<HTMLElement>('h1, h2, h3, h4');
        for (const el of headings) {
          const normalized = normalizeHeadingAnchor(el.textContent ?? '');
          if (normalized === wanted || normalized.replace(/\s+/g, '-') === wanted) {
            return el;
          }
        }
        return null;
      }

      const rawDom = editor.view.nodeDOM(match.pos);
      if (rawDom instanceof HTMLElement) {
        const summary = rawDom.matches('[data-type="toggleHeadingSummary"]')
          ? rawDom
          : rawDom.querySelector<HTMLElement>('[data-type="toggleHeadingSummary"]');
        if (summary) return summary;
      }
      try {
        const domAt = editor.view.domAtPos(
          Math.min(match.pos + 2, editor.state.doc.content.size),
        );
        const baseNode = domAt.node;
        const baseEl = baseNode instanceof HTMLElement ? baseNode : baseNode.parentElement;
        const summaryEl = baseEl?.closest<HTMLElement>('[data-type="toggleHeadingSummary"]');
        if (summaryEl) return summaryEl;
      } catch {
        // Fall through to DOM query fallback
      }
      const summaries = editor.view.dom.querySelectorAll<HTMLElement>(
        '[data-type="toggleHeadingSummary"]',
      );
      for (const el of summaries) {
        const normalized = normalizeHeadingAnchor(el.textContent ?? '');
        if (normalized === wanted || normalized.replace(/\s+/g, '-') === wanted) {
          return el;
        }
      }
      return null;
    };

    const scrollTargetIntoView = (allowRetry: boolean) => {
      if (editor.isDestroyed) return;
      const targetEl = resolveTargetElement();
      if (!targetEl) {
        if (allowRetry) {
          raf2 = requestAnimationFrame(() => scrollTargetIntoView(false));
        }
        return;
      }
      if (typeof targetEl.scrollIntoView === 'function') {
        targetEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
      }
    };

    raf1 = requestAnimationFrame(() => scrollTargetIntoView(true));

    return () => {
      cancelAnimationFrame(raf1);
      cancelAnimationFrame(raf2);
      clearTimeout(highlightTimer);
      if (!editor.isDestroyed) {
        editor.view.dispatch(
          editor.state.tr
            .setMeta('addToHistory', false)
            .setMeta(HeadingHighlightPluginKey, null),
        );
      }
    };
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

      <div className="mote-editor-surface">
        {editor && !compact && !readOnly && <ScopedDragHandle editor={editor} />}
        {editor && !readOnly && <EditorBubbleMenu editor={editor} />}
        <NoteLinkRuntimeContext.Provider value={noteLinkRuntimeValue}>
          <EditorContent editor={editor} className="mote-editor-content" />
        </NoteLinkRuntimeContext.Provider>
      </div>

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

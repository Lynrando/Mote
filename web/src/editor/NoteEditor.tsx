import { useEffect, useState } from 'react';
import type { NoteEditorProps } from './types';

/**
 * Temporary Wave 1 placeholder editor implementing `NoteEditorProps`.
 * Will be replaced by the full Tiptap v3 block editor in Wave 2 (`editor-dev`).
 */
export function NoteEditor({
  noteId,
  ydoc,
  onProjectionUpdate,
  remoteUpdateQueue,
  compact = false,
  autoFocus = false,
  readOnly = false,
  placeholder = '开始随手记录…',
  className = '',
  onSubmitShortcut,
  onFocusChange,
  onComposingChange,
}: NoteEditorProps) {
  const [text, setText] = useState<string>(() => ydoc.getText('fallback').toString());

  useEffect(() => {
    const ytext = ydoc.getText('fallback');
    setText(ytext.toString());
    const observer = () => {
      setText(ytext.toString());
    };
    ytext.observe(observer);
    return () => {
      ytext.unobserve(observer);
    };
  }, [noteId, ydoc]);

  const handleChange = (next: string) => {
    setText(next);
    const ytext = ydoc.getText('fallback');
    ydoc.transact(() => {
      if (ytext.length > 0) ytext.delete(0, ytext.length);
      if (next.length > 0) ytext.insert(0, next);
    }, 'local');

    onProjectionUpdate?.({
      plain_text: next,
      excerpt: next.replace(/\s+/g, ' ').trim().slice(0, 200),
      cover_blob_hash: '',
      blob_hashes: [],
    });
  };

  return (
    <textarea
      data-note-id={noteId}
      value={text}
      readOnly={readOnly}
      autoFocus={autoFocus}
      placeholder={placeholder}
      rows={compact ? 3 : 12}
      onChange={(e) => handleChange(e.target.value)}
      onFocus={() => onFocusChange?.(true)}
      onBlur={() => onFocusChange?.(false)}
      onCompositionStart={() => {
        remoteUpdateQueue?.pause();
        onComposingChange?.(true);
      }}
      onCompositionEnd={() => {
        remoteUpdateQueue?.resume();
        onComposingChange?.(false);
      }}
      onKeyDown={(e) => {
        if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
          onSubmitShortcut?.();
        }
      }}
      className={`w-full resize-none bg-transparent outline-none text-[#1f1f1d] placeholder:text-[#9ca3af] ${
        compact ? 'text-sm leading-relaxed' : 'text-base leading-7'
      } ${className}`}
    />
  );
}

export default NoteEditor;

import type { JSONContent } from '@tiptap/react';

export interface EditorProjectionUpdate {
  title?: string;
  plain_text: string;
  excerpt: string;
  cover_blob_hash: string;
  blob_hashes: string[];
}

export interface EditorContentChange extends EditorProjectionUpdate {
  content_json: JSONContent;
}

export interface UploadedBlobInfo {
  sha256: string;
  objectUrl: string;
  mimeType: string;
  sizeBytes: number;
  width?: number | null;
  height?: number | null;
}

export interface SlashCommandEvent {
  command: string;
  query?: string;
  noteId: string;
}

export interface NoteEditorProps {
  /** Active note ID. */
  noteId: string;
  /** Native Tiptap ProseMirror JSON content loaded from the local Go server. */
  initialContent?: JSONContent | null;
  /** External content pushed by CLI / MCP / QuickNote via SSE (applied safely when not composing). */
  externalContent?: JSONContent | null;
  /** Monotonically incremented when externalContent updates from outside this editor instance. */
  externalVersion?: number;
  /** Fired when document content changes (native JSON + projection metadata). */
  onContentChange?: (change: EditorContentChange) => void;
  /** Optional projection-only callback (alias/convenience). */
  onProjectionUpdate?: (projection: EditorProjectionUpdate) => void;
  /** Uploads a pasted or dropped image/file via POST /api/v1/blobs. */
  onUploadBlob?: (file: File | Blob) => Promise<UploadedBlobInfo>;
  /** Resolves a CAS SHA-256 hash into a displayable URL (e.g. /api/v1/blobs/<sha>?thumb=w800). */
  resolveBlobUrl?: (
    sha256: string,
    opts?: { thumb?: 'w400' | 'w800' },
  ) => Promise<string | null>;
  /** Compact mode vs full document paper canvas. */
  compact?: boolean;
  /** Automatically focus the editor upon mount without stealing focus from active inputs. */
  autoFocus?: boolean;
  /** Read-only mode (e.g. Trash preview). */
  readOnly?: boolean;
  /** Disables the touch soft-keyboard bar (e.g. desktop WebView & Quick Note floating windows). */
  disableMobileBar?: boolean;
  /** Placeholder text shown when the document is empty. */
  placeholder?: string;
  /** Optional wrapper CSS class name. */
  className?: string;
  /** Hook for app-level slash commands (e.g. /folder, /database, /tag). */
  onSlashCommand?: (event: SlashCommandEvent) => void;
  /** Fired on Cmd/Ctrl+Enter in compact mode. */
  onSubmitShortcut?: () => void;
  /** Fired on Escape when no popup menu is open and IME is not composing. */
  onEscape?: () => void;
  /** Fired when editor focus changes. */
  onFocusChange?: (focused: boolean) => void;
  /** Fired when CJK IME composition state toggles. */
  onComposingChange?: (composing: boolean) => void;
}

export type CalloutVariant = 'info' | 'tip' | 'warn' | 'note';

export interface MoteImageAttrs {
  sha256: string;
  width: number | null;
  height: number | null;
  caption: string;
}

export interface MoteAttachmentAttrs {
  sha256: string;
  filename: string;
  sizeBytes: number;
  mimeType: string;
}

export interface HighlightSwatch {
  name: string;
  label: string;
  color: string;
}

export const HIGHLIGHT_SWATCHES: readonly HighlightSwatch[] = [
  { name: 'sun', label: '柔和黄', color: '#fef08a' },
  { name: 'mint', label: '淡薄荷', color: '#bbf7d0' },
  { name: 'sky', label: '静谧蓝', color: '#bfdbfe' },
  { name: 'rose', label: '柔雾粉', color: '#fbcfe8' },
  { name: 'amber', label: '暖杏橙', color: '#fed7aa' },
] as const;

export const CALLOUT_VARIANTS: readonly {
  id: CalloutVariant;
  label: string;
  defaultEmoji: string;
}[] = [
  { id: 'info', label: '信息', defaultEmoji: 'ℹ️' },
  { id: 'tip', label: '提示', defaultEmoji: '💡' },
  { id: 'warn', label: '注意', defaultEmoji: '⚠️' },
  { id: 'note', label: '随记', defaultEmoji: '📝' },
] as const;

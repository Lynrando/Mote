import type * as Y from 'yjs';
import type { RemoteUpdateQueue } from '../sync/yjsManager';

export interface EditorProjectionUpdate {
  title?: string;
  plain_text: string;
  excerpt: string;
  cover_blob_hash: string;
  blob_hashes: string[];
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

/**
 * Stable Wave 2 interface contract for the rich-text block editor (`editor-dev` & `app-ui-dev`).
 */
export interface NoteEditorProps {
  /** Active note UUIDv7. */
  noteId: string;
  /** Per-note Y.Doc hydrated lazily by YjsManager (`ydoc.getXmlFragment('content')`). */
  ydoc: Y.Doc;
  /** Called whenever editor content updates so YjsManager can attach accurate projection metadata. */
  onProjectionUpdate?: (projection: EditorProjectionUpdate) => void;
  /** Uploads/persists a pasted or dropped image/file into local CAS BlobStore with 0ms ObjectURL preview. */
  onUploadBlob?: (file: File | Blob) => Promise<UploadedBlobInfo>;
  /** Resolves a CAS SHA-256 hash into a displayable ObjectURL (local IDB or remote fetch). */
  resolveBlobUrl?: (
    sha256: string,
    opts?: { thumb?: 'w400' | 'w800' },
  ) => Promise<string | null>;
  /**
   * IME-safe remote update buffer queue:
   * Editor MUST call `remoteUpdateQueue.pause()` on `compositionstart`
   * and `remoteUpdateQueue.resume()` on `compositionend`.
   */
  remoteUpdateQueue?: RemoteUpdateQueue;
  /** Compact mode for Inbox quick-capture composer vs full document canvas. */
  compact?: boolean;
  /** Automatically focus the editor upon mount. */
  autoFocus?: boolean;
  /** Read-only mode (e.g. Trash preview). */
  readOnly?: boolean;
  /** Placeholder text shown when the document is empty. */
  placeholder?: string;
  /** Optional wrapper CSS class name. */
  className?: string;
  /** Hook for app-level slash commands (e.g. `/db` move to database, `/tag`). */
  onSlashCommand?: (event: SlashCommandEvent) => void;
  /** Fired on Cmd/Ctrl+Enter in compact quick-capture mode. */
  onSubmitShortcut?: () => void;
  /** Fired on Escape when no popup menu is open. */
  onEscape?: () => void;
  /** Fired when editor focus changes. */
  onFocusChange?: (focused: boolean) => void;
  /** Fired when CJK IME composition state toggles. */
  onComposingChange?: (composing: boolean) => void;
}

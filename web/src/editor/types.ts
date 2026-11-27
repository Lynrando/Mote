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

export interface EditorTemplateSummary {
  id: string;
  name: string;
  icon?: string;
  description?: string;
}

export interface LinkableNoteItem {
  id: string;
  title: string;
  excerpt: string;
  folderId: string | null;
  folderPath: string;
  updatedAt: number;
}

export interface NoteHeadingItem {
  text: string;
  level: number;
  kind: 'heading' | 'toggleHeading';
}

export interface ColumnListAttrs {
  columns: number;
}

export interface ColumnAttrs {
  width: number | null;
}

export interface NoteLinkTarget {
  targetId: string | null;
  label: string;
  heading?: string;
}

export type NoteLinkTrigger = 'wikilink' | 'mention';

export interface NoteLinkAttrs {
  targetId: string | null;
  label: string;
  heading: string;
  trigger: NoteLinkTrigger;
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
  /** Optional templates exposed inside the `/` slash command menu ("操作" section). */
  templates?: EditorTemplateSummary[];
  /** Callback invoked when the user applies a template from the `/` slash command menu. */
  onApplyTemplate?: (templateId: string) => void;
  /** Fired on Cmd/Ctrl+Enter in compact mode. */
  onSubmitShortcut?: () => void;
  /** Fired on Escape when no popup menu is open and IME is not composing. */
  onEscape?: () => void;
  /** Fired when editor focus changes. */
  onFocusChange?: (focused: boolean) => void;
  /** Fired when CJK IME composition state toggles. */
  onComposingChange?: (composing: boolean) => void;
  /** Active notes available for `[[` wikilink / `@` mention autocomplete and live title sync. */
  linkableNotes?: LinkableNoteItem[];
  /** Folder ID of the current note (prioritizes same-folder matches during link lookup). */
  currentFolderId?: string | null;
  /** Invoked when the user clicks an inline `noteLink` node (including unresolved links). */
  onOpenNoteLink?: (target: NoteLinkTarget) => void;
  /** Invoked when the user chooses "+ 创建并链接" from the link autocomplete menu. */
  onCreateAndLinkNote?: (title: string) => Promise<{ id: string; title: string } | null>;
  /** Target heading text to scroll to, auto-expand if collapsed, and pulse-highlight. */
  scrollToHeading?: string | null;
  /** Fetches H1–H4 and toggle headings for a target note to power `[[note#` heading autocomplete. */
  fetchNoteHeadings?: (noteId: string) => Promise<NoteHeadingItem[]>;
  /** Localizes an external `http(s)://` image URL pasted via HTML into local CAS storage. */
  onFetchExternalImage?: (url: string) => Promise<UploadedBlobInfo | null>;
  /** Shows the faint right-edge floating tick-mark TOC (default `true`; auto-disabled in `compact` mode). */
  showToc?: boolean;
  /** Resolves expanded template JSON blocks to insert in place at the current cursor from `/` menu. */
  onInsertTemplate?: (templateId: string) => Promise<Record<string, unknown> | null>;
  /** Live embedded whiteboard previews keyed by whiteboard ID. */
  whiteboardsById?: Map<string, EmbeddedWhiteboardPreview>;
  /** Creates a new embedded whiteboard (is_embedded=true) when triggered from `/wb` slash command. */
  onCreateWhiteboard?: () => Promise<{ id: string; title: string } | null>;
  /** Opens the full-screen embedded whiteboard editor modal. */
  onOpenWhiteboardModal?: (
    whiteboardId: string,
    opts?: { title?: string; onTitleChange?: (nextTitle: string) => void },
  ) => void;
  /** Exports an embedded whiteboard as standalone SVG. */
  onExportWhiteboardSvg?: (whiteboardId: string, title?: string) => void;
}

export interface MoteWhiteboardAttrs {
  whiteboardId: string;
  title: string;
  height: number;
}

export interface EmbeddedWhiteboardPreview {
  id: string;
  title: string;
  thumbnailSvg: string;
  elementCount: number;
}

export type CalloutVariant = 'info' | 'tip' | 'warn' | 'note';

export type ToggleHeadingLevel = 1 | 2 | 3 | 4;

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

export interface TextColorSwatch {
  name: string;
  label: string;
  /** Empty string represents the default theme text color (unsetColor). */
  color: string;
}

/**
 * 9 restrained ink tones legible in both light paper and dark modes.
 */
export const TEXT_COLOR_SWATCHES: readonly TextColorSwatch[] = [
  { name: 'default', label: '默认', color: '' },
  { name: 'gray', label: '灰色', color: '#787774' },
  { name: 'brown', label: '棕色', color: '#9f6b53' },
  { name: 'orange', label: '橙色', color: '#d9730d' },
  { name: 'yellow', label: '暖黄', color: '#cb912f' },
  { name: 'green', label: '墨绿', color: '#448361' },
  { name: 'blue', label: '靛蓝', color: '#337ea9' },
  { name: 'purple', label: '雅紫', color: '#9065b0' },
  { name: 'red', label: '朱红', color: '#d44c47' },
] as const;

export interface HighlightSwatch {
  name: string;
  label: string;
  color: string;
}

/**
 * 6 low-saturation soft paper highlight tones.
 */
export const HIGHLIGHT_SWATCHES: readonly HighlightSwatch[] = [
  { name: 'sun', label: '柔和黄', color: '#fef08a' },
  { name: 'mint', label: '淡薄荷', color: '#bbf7d0' },
  { name: 'sky', label: '静谧蓝', color: '#bfdbfe' },
  { name: 'rose', label: '柔雾粉', color: '#fbcfe8' },
  { name: 'amber', label: '暖杏橙', color: '#fed7aa' },
  { name: 'lavender', label: '浅丁香', color: '#e9d5ff' },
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

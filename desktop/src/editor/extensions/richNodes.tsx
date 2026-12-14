import React, { useEffect, useState } from 'react';
import { Mark, Node, mergeAttributes, NodeViewContent, NodeViewWrapper, ReactNodeViewRenderer, type NodeViewProps } from '@tiptap/react';
import {
  ChevronRight,
  Download,
  ExternalLink,
  FileText,
  FolderOpen,
  Image as ImageIcon,
  Layers,
  Paperclip,
  Shapes,
  X,
} from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';

/* -------------------------------------------------------------------------- */
/* Inline Comment Mark (preserves { type: "comment", attrs: { threadId } })   */
/* -------------------------------------------------------------------------- */
export const CommentMarkExtension = Mark.create({
  name: 'comment',
  inclusive: false,
  excludes: '',

  addAttributes() {
    return {
      threadId: { default: '' },
    };
  },

  parseHTML() {
    return [{ tag: 'span[data-comment-thread]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'span',
      mergeAttributes(HTMLAttributes, {
        'data-comment-thread': HTMLAttributes.threadId || '',
        class: 'mote-comment-mark',
      }),
      0,
    ];
  },
});

/* -------------------------------------------------------------------------- */
/* Callout                                                                    */
/* -------------------------------------------------------------------------- */
const CALLOUT_STYLES: Record<string, string> = {
  info: 'border-blue-500/30 bg-blue-500/8',
  tip: 'border-emerald-500/30 bg-emerald-500/8',
  warn: 'border-amber-500/30 bg-amber-500/10',
  warning: 'border-amber-500/30 bg-amber-500/10',
  danger: 'border-red-500/30 bg-red-500/8',
  note: 'border-[var(--mote-border-strong)] bg-[var(--mote-card)]',
};

const CALLOUT_HUE_STYLES: Record<string, string> = {
  blue: 'border-blue-500/30 bg-blue-500/8',
  green: 'border-emerald-500/30 bg-emerald-500/8',
  amber: 'border-amber-500/30 bg-amber-500/10',
  rose: 'border-rose-500/30 bg-rose-500/8',
  purple: 'border-purple-500/30 bg-purple-500/8',
  slate: 'border-[var(--mote-border-strong)] bg-[var(--mote-card)]',
};

function CalloutView({ node, updateAttributes }: NodeViewProps) {
  const variant = String(node.attrs.variant || 'info');
  const hue = String(node.attrs.hue || '');
  const emoji = String(node.attrs.emoji || node.attrs.icon || '💡');
  const styleCls = (hue && CALLOUT_HUE_STYLES[hue]) || CALLOUT_STYLES[variant] || CALLOUT_STYLES.note;
  return (
    <NodeViewWrapper
      className={`my-3 flex items-start gap-3 rounded-xl border px-4 py-3 ${styleCls}`}
    >
      <button
        type="button"
        contentEditable={false}
        onClick={() => {
          const variants = ['info', 'tip', 'warn', 'danger', 'note'];
          const normalized = variant === 'warning' ? 'warn' : variant;
          const next = variants[(variants.indexOf(normalized) + 1) % variants.length];
          updateAttributes({ variant: next, hue: '' });
        }}
        title="Click to cycle callout style"
        className="mt-0.5 select-none text-lg leading-none cursor-pointer"
      >
        {emoji}
      </button>
      <div className="min-w-0 flex-1">
        <NodeViewContent />
      </div>
    </NodeViewWrapper>
  );
}

export const CalloutExtension = Node.create({
  name: 'callout',
  group: 'block',
  content: 'block+',
  defining: true,

  addAttributes() {
    return {
      variant: { default: 'info' },
      hue: { default: '' },
      emoji: { default: '💡' },
      icon: { default: '' },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-callout]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-callout': 'true' }), 0];
  },

  addNodeView() {
    return ReactNodeViewRenderer(CalloutView);
  },
});

/* -------------------------------------------------------------------------- */
/* Toggle Heading & Toggle Block (matches internal/tiptap schemas)            */
/* -------------------------------------------------------------------------- */
export const ToggleHeadingSummary = Node.create({
  name: 'toggleHeadingSummary',
  content: 'inline*',
  defining: true,
  parseHTML() {
    return [{ tag: 'summary[data-toggle-summary]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['summary', mergeAttributes(HTMLAttributes, { 'data-toggle-summary': 'true', class: 'list-none cursor-pointer' }), 0];
  },
});

export const ToggleHeadingContent = Node.create({
  name: 'toggleHeadingContent',
  content: 'block+',
  defining: true,
  parseHTML() {
    return [{ tag: 'div[data-toggle-content]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-toggle-content': 'true', class: 'pt-1' }), 0];
  },
});

function ToggleHeadingView({ node, updateAttributes }: NodeViewProps) {
  const open = node.attrs.open !== false;
  const level = Math.max(1, Math.min(3, Number(node.attrs.level || 2)));

  return (
    <NodeViewWrapper
      data-toggle-open={open ? 'true' : 'false'}
      data-toggle-level={String(level)}
      className="mote-toggle-heading my-2 rounded-lg border border-transparent p-1 hover:border-[var(--mote-border)]"
    >
      <div className="flex items-start gap-1.5">
        <button
          type="button"
          contentEditable={false}
          onClick={() => updateAttributes({ open: !open })}
          className="mt-1 rounded p-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <ChevronRight className={`h-4 w-4 transition-transform ${open ? 'rotate-90' : ''}`} />
        </button>
        <div className="min-w-0 flex-1">
          <NodeViewContent />
        </div>
      </div>
    </NodeViewWrapper>
  );
}

export const ToggleHeadingExtension = Node.create({
  name: 'toggleHeading',
  group: 'block',
  content: 'toggleHeadingSummary toggleHeadingContent',
  defining: true,

  addAttributes() {
    return {
      level: { default: 2 },
      open: { default: true },
    };
  },

  parseHTML() {
    return [{ tag: 'details[data-toggle-heading]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['details', mergeAttributes(HTMLAttributes, { 'data-toggle-heading': 'true', open: '' }), 0];
  },

  addNodeView() {
    return ReactNodeViewRenderer(ToggleHeadingView);
  },
});

export const ToggleBlockSummary = Node.create({
  name: 'toggleBlockSummary',
  content: 'inline*',
  defining: true,
  parseHTML() {
    return [{ tag: 'summary[data-toggle-block-summary]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['summary', mergeAttributes(HTMLAttributes, { 'data-toggle-block-summary': 'true', class: 'list-none font-medium cursor-pointer' }), 0];
  },
});

export const ToggleBlockContent = Node.create({
  name: 'toggleBlockContent',
  content: 'block+',
  defining: true,
  parseHTML() {
    return [{ tag: 'div[data-toggle-block-content]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-toggle-block-content': 'true', 'data-toggle-content': 'true', class: 'pt-1' }), 0];
  },
});

function ToggleBlockView({ node, updateAttributes }: NodeViewProps) {
  const open = node.attrs.open !== false;
  return (
    <NodeViewWrapper
      data-toggle-open={open ? 'true' : 'false'}
      className="mote-toggle-block my-1.5 rounded-lg border border-transparent p-1 hover:border-[var(--mote-border)]"
    >
      <div className="flex items-start gap-1.5">
        <button
          type="button"
          contentEditable={false}
          onClick={() => updateAttributes({ open: !open })}
          className="mt-0.5 rounded p-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-accent-soft)] cursor-pointer"
        >
          <ChevronRight className={`h-4 w-4 transition-transform ${open ? 'rotate-90' : ''}`} />
        </button>
        <div className="min-w-0 flex-1">
          <NodeViewContent />
        </div>
      </div>
    </NodeViewWrapper>
  );
}

export const ToggleBlockExtension = Node.create({
  name: 'toggleBlock',
  group: 'block',
  content: 'toggleBlockSummary toggleBlockContent',
  defining: true,

  addAttributes() {
    return {
      open: { default: true },
    };
  },

  parseHTML() {
    return [{ tag: 'details[data-toggle-block]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['details', mergeAttributes(HTMLAttributes, { 'data-toggle-block': 'true', open: '' }), 0];
  },

  addNodeView() {
    return ReactNodeViewRenderer(ToggleBlockView);
  },
});

/* -------------------------------------------------------------------------- */
/* Multi-Column Layouts (columnList + column)                                 */
/* -------------------------------------------------------------------------- */
export const ColumnExtension = Node.create({
  name: 'column',
  content: 'block+',
  isolating: true,
  addAttributes() {
    return { width: { default: null } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-column]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-mote-column': 'true',
        class: 'min-w-0 rounded-lg border border-transparent p-1 hover:border-[var(--mote-border)]',
      }),
      0,
    ];
  },
});

export const ColumnListExtension = Node.create({
  name: 'columnList',
  group: 'block',
  content: 'column+',
  addAttributes() {
    return { columns: { default: 2 } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-columns]' }];
  },
  renderHTML({ node, HTMLAttributes }) {
    const widths: number[] = [];
    node.forEach((child) => {
      const w = Number(child.attrs?.width);
      widths.push(Number.isFinite(w) && w > 0 ? w : 0);
    });
    const hasCustomWidths = widths.length >= 2 && widths.every((w) => w > 0);
    const cols = Math.max(2, Math.min(4, Number(node.attrs.columns || node.childCount || 2)));
    const template = hasCustomWidths
      ? widths.map((w) => `minmax(0, ${w}fr)`).join(' ')
      : `repeat(${cols}, minmax(0, 1fr))`;
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-mote-columns': 'true',
        class: 'mote-columns',
        style: `grid-template-columns: ${template}`,
      }),
      0,
    ];
  },
});

/* -------------------------------------------------------------------------- */
/* [[Wikilink]] Inline Node                                                   */
/* -------------------------------------------------------------------------- */
function NoteLinkView({ node }: NodeViewProps) {
  const { workspace, navigate } = useWorkspace();
  const targetId = node.attrs.targetId as string | null;
  const label = String(node.attrs.label || node.attrs.rawTarget || 'Untitled');
  const heading = String(node.attrs.heading || '');
  const [hovered, setHovered] = useState(false);

  const resolved = workspace?.notes.find(
    (n) =>
      !n.deleted_at &&
      ((targetId && n.id === targetId) || n.title.toLowerCase() === label.toLowerCase()),
  );

  return (
    <NodeViewWrapper
      as="span"
      className="relative inline-block"
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
    >
      <button
        type="button"
        onClick={(e) => {
          e.preventDefault();
          if (resolved) {
            navigate({ kind: 'note', noteId: resolved.id, heading: heading || undefined }, { split: e.metaKey || e.ctrlKey });
          }
        }}
        className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[0.92em] font-medium transition-colors cursor-pointer ${
          resolved
            ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] hover:opacity-85'
            : 'bg-zinc-500/12 text-[var(--mote-muted)] underline decoration-dashed'
        }`}
      >
        <FileText className="h-3 w-3 shrink-0" />
        <span>{heading ? `${label}#${heading}` : label}</span>
      </button>

      {hovered && resolved && (
        <div
          contentEditable={false}
          className="mote-glass pointer-events-none absolute left-0 top-full z-40 mt-1.5 w-64 rounded-xl p-3 text-left shadow-xl"
        >
          <div className="truncate text-xs font-semibold text-[var(--mote-fg)]">{resolved.title || 'Untitled'}</div>
          {resolved.excerpt && (
            <p className="mt-1 line-clamp-3 text-[11px] leading-relaxed text-[var(--mote-muted)]">
              {resolved.excerpt}
            </p>
          )}
        </div>
      )}
    </NodeViewWrapper>
  );
}

export const NoteLinkExtension = Node.create({
  name: 'noteLink',
  group: 'inline',
  inline: true,
  atom: true,

  addAttributes() {
    return {
      targetId: { default: null },
      label: { default: '' },
      rawTarget: { default: '' },
      heading: { default: '' },
      trigger: { default: 'wikilink' },
    };
  },

  parseHTML() {
    return [{ tag: 'span[data-note-link]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return ['span', mergeAttributes(HTMLAttributes, { 'data-note-link': 'true' })];
  },

  addNodeView() {
    return ReactNodeViewRenderer(NoteLinkView);
  },
});

/* -------------------------------------------------------------------------- */
/* moteImage & moteAttachment                                                 */
/* -------------------------------------------------------------------------- */
function MoteImageView({ node, updateAttributes }: NodeViewProps) {
  const { api, pushToast } = useWorkspace();
  const sha = String(node.attrs.sha256 || '');
  const caption = String(node.attrs.caption || '');
  const [lightbox, setLightbox] = useState(false);

  const handleUpload = async (file: File) => {
    try {
      const up = await api.uploadBlob(file);
      updateAttributes({ sha256: up.sha256, mimeType: up.mime_type });
    } catch (err) {
      pushToast({ kind: 'error', message: `Image upload failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  if (!sha) {
    return (
      <NodeViewWrapper className="my-3" contentEditable={false}>
        <label className="flex cursor-pointer items-center justify-center gap-2 rounded-xl border border-dashed border-[var(--mote-border-strong)] bg-[var(--mote-card)] py-7 text-sm text-[var(--mote-muted)] hover:border-[var(--mote-accent)] hover:text-[var(--mote-fg)]">
          <ImageIcon className="h-4 w-4" />
          <span>Click to upload an image</span>
          <input
            type="file"
            accept="image/*"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) void handleUpload(f);
            }}
          />
        </label>
      </NodeViewWrapper>
    );
  }

  const src = api.blobUrl(sha);

  return (
    <NodeViewWrapper className="group my-3 text-center" contentEditable={false}>
      <img
        src={src}
        alt={caption || 'Note image'}
        loading="lazy"
        onClick={() => setLightbox(true)}
        className="mx-auto max-h-[520px] max-w-full cursor-zoom-in rounded-xl border border-[var(--mote-border)] object-contain"
      />
      <input
        value={caption}
        onChange={(e) => updateAttributes({ caption: e.target.value })}
        placeholder="Add caption…"
        className={`mt-1.5 w-full bg-transparent text-center text-xs text-[var(--mote-muted)] outline-none transition-opacity ${
          caption ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus:opacity-100'
        }`}
      />
      {lightbox && (
        <div
          className="fixed inset-0 z-[75] flex items-center justify-center bg-black/75 p-6"
          onClick={() => setLightbox(false)}
        >
          <button
            type="button"
            onClick={() => setLightbox(false)}
            className="absolute top-4 right-4 rounded-full bg-white/15 p-2 text-white hover:bg-white/25 cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
          <img src={src} alt={caption} className="max-h-[90vh] max-w-[92vw] rounded-xl object-contain" />
        </div>
      )}
    </NodeViewWrapper>
  );
}

export const MoteImageExtension = Node.create({
  name: 'moteImage',
  group: 'block',
  atom: true,
  draggable: true,
  addAttributes() {
    return {
      sha256: { default: '' },
      caption: { default: '' },
      width: { default: null },
      mimeType: { default: '' },
    };
  },
  parseHTML() {
    return [{ tag: 'figure[data-mote-image]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['figure', mergeAttributes(HTMLAttributes, { 'data-mote-image': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteImageView);
  },
});

function friendlyMimeLabel(mime: string, filename: string): string {
  const m = mime.toLowerCase();
  if (m === 'application/pdf' || filename.toLowerCase().endsWith('.pdf')) return 'PDF';
  if (m.includes('wordprocessingml') || m.includes('msword')) return 'Word';
  if (m.includes('spreadsheetml') || m.includes('excel') || m === 'text/csv') return 'Spreadsheet';
  if (m.includes('presentationml') || m.includes('powerpoint')) return 'Presentation';
  if (m.includes('zip') || m.includes('tar') || m.includes('gzip')) return 'Archive';
  if (m.startsWith('audio/')) return 'Audio';
  if (m.startsWith('video/')) return 'Video';
  if (m.startsWith('image/')) return 'Image';
  if (m.startsWith('text/')) return 'Text';
  const ext = filename.includes('.') ? filename.split('.').pop()?.toUpperCase() : '';
  return ext || 'File';
}

function MoteAttachmentView({ node }: NodeViewProps) {
  const { api, pushToast } = useWorkspace();
  const sha = String(node.attrs.sha256 || '');
  const filename = String(node.attrs.filename || 'Attachment');
  const mime = String(node.attrs.mimeType || '');
  const sizeBytes = Number(node.attrs.sizeBytes || 0);
  const url = sha ? api.blobUrl(sha) : '';
  const isAudio = mime.startsWith('audio/');
  const label = friendlyMimeLabel(mime, filename);

  return (
    <NodeViewWrapper className="my-2.5" contentEditable={false}>
      <div className="mote-card flex items-center justify-between gap-3 rounded-xl px-4 py-3">
        <div className="flex min-w-0 items-center gap-3">
          <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
            <Paperclip className="h-4 w-4" />
          </div>
          <div className="min-w-0">
            <div className="truncate text-sm font-medium">{filename}</div>
            <div className="text-xs text-[var(--mote-muted)]">
              {label} {sizeBytes > 0 ? `· ${(sizeBytes / 1024).toFixed(1)} KB` : ''}
            </div>
            {isAudio && url && <audio controls src={url} className="mt-2 h-8 max-w-xs" />}
          </div>
        </div>
        {sha && (
          <div className="flex shrink-0 items-center gap-1.5">
            {window.moteDesktop ? (
              <>
                <button
                  type="button"
                  onClick={async () => {
                    const res = await window.moteDesktop?.openBlob(sha, filename);
                    if (res && !res.ok) pushToast({ kind: 'error', message: res.error || 'Could not open attachment' });
                  }}
                  className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 text-xs font-medium hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                >
                  <ExternalLink className="h-3.5 w-3.5" />
                  Open
                </button>
                <button
                  type="button"
                  title="Reveal in Folder"
                  onClick={async () => {
                    const res = await window.moteDesktop?.revealBlob(sha);
                    if (res && !res.ok) pushToast({ kind: 'error', message: res.error || 'File not found on disk' });
                  }}
                  className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <FolderOpen className="h-3.5 w-3.5" />
                </button>
              </>
            ) : (
              url && (
                <a
                  href={url}
                  download={filename}
                  className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 text-xs font-medium hover:bg-[var(--mote-accent-soft)]"
                >
                  <Download className="h-3.5 w-3.5" />
                  Download
                </a>
              )
            )}
          </div>
        )}
      </div>
    </NodeViewWrapper>
  );
}

export const MoteAttachmentExtension = Node.create({
  name: 'moteAttachment',
  group: 'block',
  atom: true,
  addAttributes() {
    return {
      sha256: { default: '' },
      filename: { default: '' },
      mimeType: { default: '' },
      sizeBytes: { default: 0 },
    };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-attachment]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-attachment': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteAttachmentView);
  },
});

/* -------------------------------------------------------------------------- */
/* Embedded Blocks: moteEmbed (![[Note]]), moteCollection, moteWhiteboard     */
/* -------------------------------------------------------------------------- */
function MoteEmbedView({ node }: NodeViewProps) {
  const { api, workspace, navigate } = useWorkspace();
  const target = String(node.attrs.target || '');
  const targetId = String(node.attrs.targetId || '');
  const heading = String(node.attrs.heading || '');
  const [excerpt, setExcerpt] = useState('');

  const match = workspace?.notes.find(
    (n) => !n.deleted_at && ((targetId && n.id === targetId) || n.title.toLowerCase() === target.toLowerCase()),
  );

  useEffect(() => {
    if (!match) return;
    let active = true;
    void api.getNote(match.id).then((detail) => {
      if (active) setExcerpt(detail.plain_text?.slice(0, 420) || detail.excerpt || '');
    }).catch(() => {});
    return () => {
      active = false;
    };
  }, [api, match]);

  return (
    <NodeViewWrapper className="my-3" contentEditable={false}>
      <div className="rounded-xl border-l-3 border border-[var(--mote-border)] border-l-[var(--mote-accent)] bg-[var(--mote-card)] p-3.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-xs font-semibold text-[var(--mote-accent)]">
            <FileText className="h-3.5 w-3.5" />
            <span>{match?.title || target || 'Embedded Note'}{heading ? ` · #${heading}` : ''}</span>
          </div>
          {match && (
            <button
              type="button"
              onClick={() => navigate({ kind: 'note', noteId: match.id, heading: heading || undefined })}
              className="inline-flex items-center gap-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              Open <ExternalLink className="h-3 w-3" />
            </button>
          )}
        </div>
        <p className="mt-1.5 whitespace-pre-wrap text-sm leading-relaxed text-[var(--mote-muted)]">
          {excerpt || (match ? 'Empty note' : 'Target note not found')}
        </p>
      </div>
    </NodeViewWrapper>
  );
}

export const MoteEmbedExtension = Node.create({
  name: 'moteEmbed',
  group: 'block',
  atom: true,
  addAttributes() {
    return { target: { default: '' }, targetId: { default: '' }, heading: { default: '' } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-embed]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-embed': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteEmbedView);
  },
});

function MoteCollectionEmbedView({ node }: NodeViewProps) {
  const { workspace, navigate } = useWorkspace();
  const colId = String(node.attrs.collectionId || node.attrs.databaseId || '');
  const col = workspace?.databases.find((d) => !d.deleted_at && d.id === colId);
  const rows = (workspace?.notes || []).filter((n) => !n.deleted_at && n.database_id === colId).slice(0, 6);

  return (
    <NodeViewWrapper className="my-3" contentEditable={false}>
      <div className="mote-card overflow-hidden rounded-xl">
        <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-3.5 py-2.5">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <Layers className="h-4 w-4 text-[var(--mote-accent)]" />
            <span>{col?.name || String(node.attrs.title || 'Collection')}</span>
          </div>
          {col && (
            <button
              type="button"
              onClick={() => navigate({ kind: 'collection', collectionId: col.id })}
              className="inline-flex items-center gap-1 text-xs text-[var(--mote-accent)] hover:underline cursor-pointer"
            >
              Open Collection <ExternalLink className="h-3 w-3" />
            </button>
          )}
        </div>
        <div className="divide-y divide-[var(--mote-border)]">
          {rows.length === 0 ? (
            <div className="px-3.5 py-4 text-xs text-[var(--mote-muted)]">No records yet</div>
          ) : (
            rows.map((r) => (
              <button
                key={r.id}
                type="button"
                onClick={() => navigate({ kind: 'note', noteId: r.id })}
                className="flex w-full items-center justify-between px-3.5 py-2 text-left text-sm hover:bg-[var(--mote-accent-soft)] cursor-pointer"
              >
                <span className="truncate font-medium">{r.title || 'Untitled'}</span>
                <span className="text-xs text-[var(--mote-muted)]">{r.tags.slice(0, 2).map((t) => `#${t}`).join(' ')}</span>
              </button>
            ))
          )}
        </div>
      </div>
    </NodeViewWrapper>
  );
}

export const MoteCollectionExtension = Node.create({
  name: 'moteCollection',
  group: 'block',
  atom: true,
  addAttributes() {
    return { collectionId: { default: '' }, databaseId: { default: '' }, title: { default: '' } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-collection]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-collection': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteCollectionEmbedView);
  },
});

function MoteWhiteboardEmbedView({ node }: NodeViewProps) {
  const { workspace, navigate } = useWorkspace();
  const wbId = String(node.attrs.whiteboardId || '');
  const wb = workspace?.whiteboards.find((w) => !w.deleted_at && w.id === wbId);

  return (
    <NodeViewWrapper className="my-3" contentEditable={false}>
      <div className="mote-card overflow-hidden rounded-xl">
        <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-3.5 py-2.5">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <Shapes className="h-4 w-4 text-[var(--mote-accent)]" />
            <span>{wb?.title || String(node.attrs.title || 'Canvas')}</span>
          </div>
          {wb && (
            <button
              type="button"
              onClick={() => navigate({ kind: 'whiteboard', whiteboardId: wb.id })}
              className="inline-flex items-center gap-1 text-xs text-[var(--mote-accent)] hover:underline cursor-pointer"
            >
              Edit Canvas <ExternalLink className="h-3 w-3" />
            </button>
          )}
        </div>
        <div
          onClick={() => wb && navigate({ kind: 'whiteboard', whiteboardId: wb.id })}
          className="flex h-48 cursor-pointer items-center justify-center p-3 hover:opacity-90"
        >
          {wb?.thumbnail_svg ? (
            <div className="h-full w-full [&>svg]:h-full [&>svg]:w-full" dangerouslySetInnerHTML={{ __html: wb.thumbnail_svg }} />
          ) : (
            <span className="text-xs text-[var(--mote-muted)]">Click to draw on Canvas</span>
          )}
        </div>
      </div>
    </NodeViewWrapper>
  );
}

export const MoteWhiteboardExtension = Node.create({
  name: 'moteWhiteboard',
  group: 'block',
  atom: true,
  addAttributes() {
    return { whiteboardId: { default: '' }, title: { default: '' }, height: { default: 280 } };
  },
  parseHTML() {
    return [{ tag: 'div[data-mote-whiteboard]' }];
  },
  renderHTML({ HTMLAttributes }) {
    return ['div', mergeAttributes(HTMLAttributes, { 'data-mote-whiteboard': 'true' })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(MoteWhiteboardEmbedView);
  },
});

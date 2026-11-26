import { useState } from 'react';
import {
  Node,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  mergeAttributes,
  type ReactNodeViewProps,
} from '@tiptap/react';
import {
  Download,
  File as FileIcon,
  FileArchive,
  FileAudio,
  FileCode,
  FileSpreadsheet,
  FileText,
  FileVideo,
  WifiOff,
} from 'lucide-react';
import { formatFileSize, getCachedBlobPreviewUrl } from '../blobCache';
import { normalizeSha256 } from '../projection';
import type { NoteEditorProps } from '../types';

export interface MoteAttachmentOptions {
  getResolveBlobUrl: () => NoteEditorProps['resolveBlobUrl'];
}

function getFileIcon(mimeType: string, filename: string) {
  const lowerMime = mimeType.toLowerCase();
  const ext = filename.split('.').pop()?.toLowerCase() ?? '';

  if (lowerMime.startsWith('audio/') || ['mp3', 'wav', 'm4a', 'flac', 'ogg'].includes(ext)) {
    return FileAudio;
  }
  if (lowerMime.startsWith('video/') || ['mp4', 'mov', 'webm', 'mkv'].includes(ext)) {
    return FileVideo;
  }
  if (
    lowerMime.includes('zip') ||
    lowerMime.includes('tar') ||
    lowerMime.includes('gzip') ||
    ['zip', 'tar', 'gz', '7z', 'rar'].includes(ext)
  ) {
    return FileArchive;
  }
  if (
    lowerMime.includes('spreadsheet') ||
    lowerMime.includes('excel') ||
    ['csv', 'xls', 'xlsx', 'numbers'].includes(ext)
  ) {
    return FileSpreadsheet;
  }
  if (
    lowerMime.includes('json') ||
    lowerMime.includes('javascript') ||
    lowerMime.includes('typescript') ||
    ['js', 'ts', 'tsx', 'jsx', 'py', 'go', 'rs', 'json', 'yaml', 'yml', 'toml', 'sh'].includes(ext)
  ) {
    return FileCode;
  }
  if (
    lowerMime.includes('pdf') ||
    lowerMime.startsWith('text/') ||
    ['pdf', 'md', 'txt', 'doc', 'docx', 'rtf'].includes(ext)
  ) {
    return FileText;
  }
  return FileIcon;
}

function MoteAttachmentNodeView({ node, selected, extension }: ReactNodeViewProps) {
  const sha256 = normalizeSha256(node.attrs.sha256);
  const filename =
    typeof node.attrs.filename === 'string' && node.attrs.filename.trim()
      ? node.attrs.filename.trim()
      : '未命名附件';
  const sizeBytes = typeof node.attrs.sizeBytes === 'number' ? node.attrs.sizeBytes : 0;
  const mimeType = typeof node.attrs.mimeType === 'string' ? node.attrs.mimeType : '';

  const [downloading, setDownloading] = useState(false);
  const [offlineUnavailable, setOfflineUnavailable] = useState(false);

  const Icon = getFileIcon(mimeType, filename);
  const extLabel = filename.includes('.')
    ? filename.split('.').pop()?.slice(0, 6).toUpperCase()
    : mimeType.split('/').pop()?.slice(0, 8).toUpperCase();

  const handleDownload = async () => {
    if (!sha256 || downloading) return;
    setDownloading(true);
    setOfflineUnavailable(false);
    try {
      const resolveBlobUrl = (extension.options as MoteAttachmentOptions).getResolveBlobUrl?.();
      const url = getCachedBlobPreviewUrl(sha256) ?? (resolveBlobUrl ? await resolveBlobUrl(sha256) : null);
      if (!url) {
        setOfflineUnavailable(true);
        return;
      }
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      a.rel = 'noopener noreferrer';
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
    } catch {
      setOfflineUnavailable(true);
    } finally {
      setDownloading(false);
    }
  };

  return (
    <NodeViewWrapper
      className={`mote-attachment-card ${selected ? 'is-selected' : ''}`}
      data-type="mote-attachment"
      data-sha256={sha256}
      contentEditable={false}
    >
      <div className="mote-attachment-icon">
        <Icon size={20} strokeWidth={1.75} />
      </div>

      <div className="mote-attachment-meta">
        <div className="mote-attachment-name" title={filename}>
          {filename}
        </div>
        <div className="mote-attachment-sub">
          <span>{formatFileSize(sizeBytes)}</span>
          {extLabel && <span className="mote-attachment-ext">{extLabel}</span>}
          {offlineUnavailable && (
            <span className="mote-attachment-offline">
              <WifiOff size={12} /> 离线未缓存
            </span>
          )}
        </div>
      </div>

      <button
        type="button"
        className="mote-attachment-download-btn"
        aria-label={`下载 ${filename}`}
        disabled={!sha256 || downloading}
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => void handleDownload()}
      >
        <Download size={15} strokeWidth={1.8} />
        <span>{downloading ? '获取中…' : '下载'}</span>
      </button>
    </NodeViewWrapper>
  );
}

export const MoteAttachment = Node.create<MoteAttachmentOptions>({
  name: 'moteAttachment',
  group: 'block',
  atom: true,
  draggable: true,
  selectable: true,

  addOptions() {
    return {
      getResolveBlobUrl: () => undefined,
    };
  },

  addAttributes() {
    return {
      sha256: {
        default: '',
        parseHTML: (el) => normalizeSha256(el.getAttribute('data-sha256') ?? el.getAttribute('sha256')),
        renderHTML: (attrs) => {
          const sha = normalizeSha256(attrs.sha256);
          return sha ? { 'data-sha256': sha } : {};
        },
      },
      filename: {
        default: 'attachment',
        parseHTML: (el) => el.getAttribute('data-filename') || 'attachment',
        renderHTML: (attrs) => ({
          'data-filename': typeof attrs.filename === 'string' ? attrs.filename : 'attachment',
        }),
      },
      sizeBytes: {
        default: 0,
        parseHTML: (el) => Number(el.getAttribute('data-size-bytes') || 0) || 0,
        renderHTML: (attrs) => ({
          'data-size-bytes': String(typeof attrs.sizeBytes === 'number' ? attrs.sizeBytes : 0),
        }),
      },
      mimeType: {
        default: 'application/octet-stream',
        parseHTML: (el) => el.getAttribute('data-mime-type') || 'application/octet-stream',
        renderHTML: (attrs) => ({
          'data-mime-type':
            typeof attrs.mimeType === 'string' ? attrs.mimeType : 'application/octet-stream',
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="mote-attachment"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'mote-attachment',
        class: 'mote-attachment-card',
      }),
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(MoteAttachmentNodeView);
  },
});

import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Node,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  mergeAttributes,
  type ReactNodeViewProps,
} from '@tiptap/react';
import { CloudCheck, ImageOff, Loader2, Maximize2, RefreshCw } from 'lucide-react';
import {
  cacheBlobPreviewUrl,
  getCachedBlobPreviewUrl,
  getCachedBlobStatus,
} from '../blobCache';
import { normalizeSha256 } from '../projection';
import type { NoteEditorProps } from '../types';

export interface MoteImageOptions {
  getResolveBlobUrl: () => NoteEditorProps['resolveBlobUrl'];
  getOnOpenLightbox: () =>
    | ((info: { sha256: string; caption: string; initialUrl: string | null }) => void)
    | undefined;
}

type ImageLoadState = 'loading' | 'ready' | 'offline';

function MoteImageNodeView({
  node,
  selected,
  updateAttributes,
  editor,
  extension,
}: ReactNodeViewProps) {
  const sha256 = normalizeSha256(node.attrs.sha256);
  const storedWidth = typeof node.attrs.width === 'number' && node.attrs.width > 0 ? node.attrs.width : null;
  const storedHeight = typeof node.attrs.height === 'number' && node.attrs.height > 0 ? node.attrs.height : null;
  const caption = typeof node.attrs.caption === 'string' ? node.attrs.caption : '';

  const initialCached = sha256 ? getCachedBlobPreviewUrl(sha256) : null;
  const [srcUrl, setSrcUrl] = useState<string | null>(initialCached);
  const [status, setStatus] = useState<ImageLoadState>(initialCached ? 'ready' : 'loading');
  const [retryCount, setRetryCount] = useState(0);
  const [dragWidth, setDragWidth] = useState<number | null>(null);
  const [localCaption, setLocalCaption] = useState(caption);
  const captionComposingRef = useRef(false);
  const figureRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!captionComposingRef.current) {
      setLocalCaption(caption);
    }
  }, [caption]);

  const loadBlob = useCallback(async () => {
    if (!sha256) {
      setSrcUrl(null);
      setStatus('offline');
      return;
    }

    const cached = getCachedBlobPreviewUrl(sha256);
    if (cached) {
      setSrcUrl(cached);
      setStatus('ready');
      return;
    }

    const resolveBlobUrl = (extension.options as MoteImageOptions).getResolveBlobUrl?.();
    if (!resolveBlobUrl) {
      setSrcUrl(null);
      setStatus('offline');
      return;
    }

    setStatus('loading');
    try {
      const thumbUrl = await resolveBlobUrl(sha256, { thumb: 'w800' });
      const resolved = thumbUrl ?? (await resolveBlobUrl(sha256));
      if (resolved) {
        cacheBlobPreviewUrl(sha256, resolved, 'synced');
        setSrcUrl(resolved);
        setStatus('ready');
      } else {
        setSrcUrl(null);
        setStatus('offline');
      }
    } catch {
      setSrcUrl(null);
      setStatus('offline');
    }
  }, [sha256, extension.options]);

  useEffect(() => {
    let active = true;
    void loadBlob().then(() => {
      if (!active) return;
    });
    return () => {
      active = false;
    };
  }, [loadBlob, retryCount]);

  const handleResizePointerDown = (side: 'left' | 'right', event: React.MouseEvent) => {
    if (!editor.isEditable) return;
    event.preventDefault();
    event.stopPropagation();

    const frameEl = figureRef.current;
    if (!frameEl) return;

    const startX = event.clientX;
    const startWidth = frameEl.getBoundingClientRect().width || storedWidth || 480;
    const parentWidth = frameEl.parentElement?.getBoundingClientRect().width || 720;
    const minWidth = 140;
    const maxWidth = Math.max(minWidth, Math.round(parentWidth));
    let latestWidth = Math.round(startWidth);

    const onMouseMove = (moveEvt: MouseEvent) => {
      const delta = moveEvt.clientX - startX;
      const signedDelta = side === 'right' ? delta : -delta;
      latestWidth = Math.round(Math.max(minWidth, Math.min(maxWidth, startWidth + signedDelta)));
      setDragWidth(latestWidth);
    };

    const onMouseUp = () => {
      document.removeEventListener('mousemove', onMouseMove);
      document.removeEventListener('mouseup', onMouseUp);
      setDragWidth(null);
      updateAttributes({ width: latestWidth });
    };

    document.addEventListener('mousemove', onMouseMove);
    document.addEventListener('mouseup', onMouseUp);
  };

  const handleOpenLightbox = () => {
    if (!sha256) return;
    const opener = (extension.options as MoteImageOptions).getOnOpenLightbox?.();
    opener?.({ sha256, caption, initialUrl: srcUrl });
  };

  const activeWidth = dragWidth ?? storedWidth;
  const cachedStatus = sha256 ? getCachedBlobStatus(sha256) : null;

  return (
    <NodeViewWrapper
      className={`mote-image-block ${selected ? 'is-selected' : ''} ${dragWidth !== null ? 'is-resizing' : ''}`}
      data-type="mote-image"
      data-sha256={sha256}
      contentEditable={false}
    >
      <div
        ref={figureRef}
        className="mote-image-frame"
        style={activeWidth ? { width: `${activeWidth}px`, maxWidth: '100%' } : undefined}
      >
        {status === 'ready' && srcUrl ? (
          <>
            <img
              src={srcUrl}
              alt={caption || '笔记图片'}
              width={storedWidth ?? undefined}
              height={storedHeight ?? undefined}
              className="mote-image-img"
              draggable={false}
              onClick={handleOpenLightbox}
            />
            <div className="mote-image-overlay-badges">
              <button
                type="button"
                className="mote-image-zoom-btn"
                aria-label="放大预览图片"
                onMouseDown={(e) => e.preventDefault()}
                onClick={handleOpenLightbox}
              >
                <Maximize2 size={13} />
              </button>
              <span
                className={`mote-image-status-badge ${
                  cachedStatus === 'local' ? 'is-local' : 'is-synced'
                }`}
                title={cachedStatus === 'local' ? '已保存在本地 CAS' : '已就绪'}
              >
                <CloudCheck size={12} />
                <span>{cachedStatus === 'local' ? '本地已存' : '已就绪'}</span>
              </span>
            </div>
          </>
        ) : status === 'loading' ? (
          <div className="mote-image-placeholder">
            <Loader2 size={18} className="mote-spin" />
            <span>正在加载图片…</span>
          </div>
        ) : (
          <div className="mote-image-placeholder is-offline">
            <ImageOff size={18} />
            <span>离线未缓存</span>
            {sha256 && (
              <button
                type="button"
                className="mote-image-retry-btn"
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setRetryCount((c) => c + 1)}
              >
                <RefreshCw size={12} />
                <span>重试</span>
              </button>
            )}
          </div>
        )}

        {editor.isEditable && status === 'ready' && (
          <>
            <div
              className="mote-image-resize-handle mote-image-resize-handle--left"
              role="separator"
              aria-label="拖拽调整图片宽度"
              onMouseDown={(e) => handleResizePointerDown('left', e)}
            />
            <div
              className="mote-image-resize-handle mote-image-resize-handle--right"
              role="separator"
              aria-label="拖拽调整图片宽度"
              onMouseDown={(e) => handleResizePointerDown('right', e)}
            />
          </>
        )}
      </div>

      {editor.isEditable ? (
        <input
          type="text"
          className="mote-image-caption-input"
          placeholder="添加图片说明…"
          value={localCaption}
          onCompositionStart={() => {
            captionComposingRef.current = true;
          }}
          onCompositionEnd={(e) => {
            captionComposingRef.current = false;
            const next = e.currentTarget.value;
            setLocalCaption(next);
            updateAttributes({ caption: next });
          }}
          onChange={(e) => {
            const next = e.target.value;
            setLocalCaption(next);
            if (!captionComposingRef.current) {
              updateAttributes({ caption: next });
            }
          }}
          onKeyDown={(e) => {
            e.stopPropagation();
            if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
              e.currentTarget.blur();
              editor.commands.focus();
            }
          }}
        />
      ) : caption ? (
        <figcaption className="mote-image-caption-text">{caption}</figcaption>
      ) : null}
    </NodeViewWrapper>
  );
}

export const MoteImage = Node.create<MoteImageOptions>({
  name: 'moteImage',
  group: 'block',
  atom: true,
  draggable: true,
  selectable: true,

  addOptions() {
    return {
      getResolveBlobUrl: () => undefined,
      getOnOpenLightbox: () => undefined,
    };
  },

  addAttributes() {
    return {
      sha256: {
        default: '',
        parseHTML: (el) =>
          normalizeSha256(
            el.getAttribute('data-sha256') ??
              el.getAttribute('sha256') ??
              el.getAttribute('blobHash'),
          ),
        renderHTML: (attrs) => {
          const sha = normalizeSha256(attrs.sha256);
          return sha ? { 'data-sha256': sha } : {};
        },
      },
      width: {
        default: null,
        parseHTML: (el) => {
          const raw = el.getAttribute('data-width') ?? el.getAttribute('width');
          const parsed = raw ? Number(raw) : NaN;
          return Number.isFinite(parsed) && parsed > 0 ? parsed : null;
        },
        renderHTML: (attrs) =>
          typeof attrs.width === 'number' && attrs.width > 0
            ? { 'data-width': String(Math.round(attrs.width)) }
            : {},
      },
      height: {
        default: null,
        parseHTML: (el) => {
          const raw = el.getAttribute('data-height') ?? el.getAttribute('height');
          const parsed = raw ? Number(raw) : NaN;
          return Number.isFinite(parsed) && parsed > 0 ? parsed : null;
        },
        renderHTML: (attrs) =>
          typeof attrs.height === 'number' && attrs.height > 0
            ? { 'data-height': String(Math.round(attrs.height)) }
            : {},
      },
      caption: {
        default: '',
        parseHTML: (el) => el.getAttribute('data-caption') ?? el.getAttribute('alt') ?? '',
        renderHTML: (attrs) =>
          typeof attrs.caption === 'string' && attrs.caption
            ? { 'data-caption': attrs.caption }
            : {},
      },
    };
  },

  parseHTML() {
    return [{ tag: 'figure[data-type="mote-image"]' }, { tag: 'div[data-type="mote-image"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'figure',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'mote-image',
        class: 'mote-image-block',
      }),
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(MoteImageNodeView);
  },
});

import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { Download, X } from 'lucide-react';
import { getCachedBlobPreviewUrl } from '../blobCache';
import type { NoteEditorProps } from '../types';

export interface LightboxState {
  sha256: string;
  caption: string;
  initialUrl: string | null;
}

interface ImageLightboxProps {
  state: LightboxState | null;
  resolveBlobUrl?: NoteEditorProps['resolveBlobUrl'];
  onClose: () => void;
}

export function ImageLightbox({ state, resolveBlobUrl, onClose }: ImageLightboxProps) {
  const [fullUrl, setFullUrl] = useState<string | null>(null);

  useEffect(() => {
    if (!state) {
      setFullUrl(null);
      return;
    }

    let cancelled = false;
    const cached = getCachedBlobPreviewUrl(state.sha256);
    setFullUrl(cached || state.initialUrl);

    if (resolveBlobUrl && state.sha256) {
      void resolveBlobUrl(state.sha256)
        .then((resolved) => {
          if (!cancelled && resolved) {
            setFullUrl(resolved);
          }
        })
        .catch(() => {
          // Keep initialUrl if full resolution fails offline
        });
    }

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      cancelled = true;
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [state, resolveBlobUrl, onClose]);

  if (!state || typeof document === 'undefined') return null;

  const displayUrl = fullUrl || state.initialUrl;

  return createPortal(
    <div
      className="mote-lightbox-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={state.caption || '图片预览'}
      onClick={onClose}
    >
      <div className="mote-lightbox-toolbar" onClick={(e) => e.stopPropagation()}>
        {displayUrl && (
          <a
            href={displayUrl}
            download={`${state.sha256.slice(0, 12)}.png`}
            className="mote-lightbox-btn"
            aria-label="下载原图"
          >
            <Download size={16} />
          </a>
        )}
        <button
          type="button"
          className="mote-lightbox-btn"
          aria-label="关闭预览"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>

      <div className="mote-lightbox-stage" onClick={(e) => e.stopPropagation()}>
        {displayUrl ? (
          <img
            src={displayUrl}
            alt={state.caption || '笔记图片'}
            className="mote-lightbox-img"
          />
        ) : (
          <div className="mote-lightbox-empty">图片暂不可用</div>
        )}
        {state.caption && <p className="mote-lightbox-caption">{state.caption}</p>}
      </div>
    </div>,
    document.body,
  );
}

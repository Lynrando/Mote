import { useCallback, useEffect, useState } from 'react';
import type { UploadedBlobInfo } from '../editor';
import type { NoteDocSession } from '../sync';
import { useMote } from './moteContext';

async function readImageDimensions(file: Blob): Promise<{ width: number | null; height: number | null }> {
  if (!file.type.startsWith('image/') || typeof window === 'undefined' || typeof Image === 'undefined') {
    return { width: null, height: null };
  }
  if (typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') {
    return { width: null, height: null };
  }
  const url = URL.createObjectURL(file);
  try {
    return await new Promise((resolve) => {
      const img = new Image();
      img.onload = () => resolve({ width: img.naturalWidth || null, height: img.naturalHeight || null });
      img.onerror = () => resolve({ width: null, height: null });
      img.src = url;
    });
  } finally {
    URL.revokeObjectURL(url);
  }
}

export function useBlobHelpers() {
  const { services, isConnected } = useMote();

  const onUploadBlob = useCallback(
    async (file: File | Blob): Promise<UploadedBlobInfo> => {
      const dims = await readImageDimensions(file);
      const { record, objectUrl } = await services.blobStore.saveLocalBlob(file, {
        mimeType: file.type || 'application/octet-stream',
        width: dims.width,
        height: dims.height,
      });
      return {
        sha256: record.sha256,
        objectUrl,
        mimeType: record.mime_type,
        sizeBytes: record.size_bytes,
        width: record.width,
        height: record.height,
      };
    },
    [services.blobStore],
  );

  const resolveBlobUrl = useCallback(
    async (sha256: string, opts?: { thumb?: 'w400' | 'w800' }): Promise<string | null> => {
      if (!sha256) return null;
      try {
        return await services.blobStore.resolveBlobUrl(sha256, {
          thumb: opts?.thumb,
          apiClient: isConnected ? services.apiClient : undefined,
        });
      } catch {
        return null;
      }
    },
    [services.blobStore, services.apiClient, isConnected],
  );

  return { onUploadBlob, resolveBlobUrl };
}

export function useBlobUrl(sha256: string | null | undefined, thumb?: 'w400' | 'w800'): string | null {
  const { resolveBlobUrl } = useBlobHelpers();
  const [url, setUrl] = useState<string | null>(null);

  useEffect(() => {
    if (!sha256) {
      setUrl(null);
      return;
    }
    let active = true;
    void resolveBlobUrl(sha256, thumb ? { thumb } : undefined).then((resolved) => {
      if (active) setUrl(resolved);
    });
    return () => {
      active = false;
    };
  }, [sha256, thumb, resolveBlobUrl]);

  return url;
}

export function useNoteSession(noteId: string | null): NoteDocSession | null {
  const { services } = useMote();
  const [session, setSession] = useState<NoteDocSession | null>(null);

  useEffect(() => {
    if (!noteId) {
      setSession(null);
      return;
    }

    let cancelled = false;
    let opened: NoteDocSession | null = null;

    void services.yjsManager.openNote(noteId).then((s) => {
      if (cancelled) {
        void s.release();
        return;
      }
      opened = s;
      setSession(s);
    });

    return () => {
      cancelled = true;
      setSession(null);
      if (opened) {
        void opened.release();
      }
    };
  }, [noteId, services.yjsManager]);

  return session;
}

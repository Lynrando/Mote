import { useCallback, useEffect, useState } from 'react';
import type { NoteDetail } from '../core/types';
import type { UploadedBlobInfo } from '../editor/types';
import { useMote } from './moteContext';

export function useBlobHelpers() {
  const { api } = useMote();

  const onUploadBlob = useCallback(
    async (file: File | Blob): Promise<UploadedBlobInfo> => {
      const res = await api.uploadBlob(file);
      const url = res.url
        ? res.url.startsWith('http') || res.url.startsWith('/')
          ? `${api.baseUrl}${res.url.startsWith('/') ? res.url : ''}`
          : res.url
        : api.getBlobUrl(res.sha256);
      return {
        sha256: res.sha256,
        objectUrl: res.url.startsWith('http') ? res.url : url,
        mimeType: res.mime_type || file.type || 'application/octet-stream',
        sizeBytes: res.size_bytes || file.size || 0,
        width: res.width ?? null,
        height: res.height ?? null,
      };
    },
    [api],
  );

  const resolveBlobUrl = useCallback(
    async (sha256: string, opts?: { thumb?: 'w400' | 'w800' }): Promise<string | null> => {
      if (!sha256) return null;
      return api.getBlobUrl(sha256, opts);
    },
    [api],
  );

  return { onUploadBlob, resolveBlobUrl };
}

export function useNoteDetail(noteId: string | null) {
  const { api, lastEvent, eventVersion, isRecentLocalNoteWrite } = useMote();
  const [detail, setDetail] = useState<NoteDetail | null>(null);
  const [loading, setLoading] = useState<boolean>(Boolean(noteId));
  const [externalVersion, setExternalVersion] = useState(0);

  // Initial fetch whenever noteId changes
  useEffect(() => {
    if (!noteId) {
      setDetail(null);
      setLoading(false);
      return;
    }

    let cancelled = false;
    setLoading(true);
    setDetail(null);

    void api
      .getNote(noteId)
      .then((res) => {
        if (cancelled) return;
        setDetail(res);
        setLoading(false);
      })
      .catch(() => {
        if (cancelled) return;
        setDetail(null);
        setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [noteId, api]);

  // Live refresh when an EXTERNAL writer (CLI / MCP / QuickNote) modifies this note
  useEffect(() => {
    if (!noteId || !lastEvent) return;
    if (lastEvent.entity !== 'note' || lastEvent.id !== noteId) return;
    if (isRecentLocalNoteWrite(noteId)) return;

    let cancelled = false;
    void api
      .getNote(noteId)
      .then((res) => {
        if (cancelled) return;
        setDetail(res);
        setExternalVersion((v) => v + 1);
      })
      .catch(() => {
        // Note may have been deleted
      });

    return () => {
      cancelled = true;
    };
  }, [noteId, lastEvent, eventVersion, api, isRecentLocalNoteWrite]);

  return { detail, setDetail, loading, externalVersion };
}

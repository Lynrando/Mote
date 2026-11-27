import { useCallback, useEffect, useRef, useState } from 'react';
import type { BacklinkItem, NoteDetail, OutlinkItem } from '../core/types';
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

export function useNoteDetail(noteId: string | null, workspaceBacklinkCount?: number) {
  const { api, lastEvent, eventVersion, isRecentLocalNoteWrite } = useMote();
  const [detail, setDetail] = useState<NoteDetail | null>(null);
  const [backlinks, setBacklinks] = useState<BacklinkItem[]>([]);
  const [outlinks, setOutlinks] = useState<OutlinkItem[]>([]);
  const [loading, setLoading] = useState<boolean>(Boolean(noteId));
  const [externalVersion, setExternalVersion] = useState(0);

  const activeNoteIdRef = useRef<string | null>(noteId);
  activeNoteIdRef.current = noteId;
  const backlinksReqIdRef = useRef(0);
  const prevCountRef = useRef<{ noteId: string | null; count: number | undefined }>({
    noteId: null,
    count: undefined,
  });

  const refreshBacklinks = useCallback(async () => {
    const targetId = activeNoteIdRef.current;
    if (!targetId) return;
    const reqId = ++backlinksReqIdRef.current;
    try {
      const res = await api.getBacklinks(targetId);
      if (activeNoteIdRef.current !== targetId || reqId !== backlinksReqIdRef.current) return;
      setBacklinks(res.backlinks ?? []);
      setOutlinks(res.outlinks ?? []);
    } catch {
      // Keep last known backlinks on transient failure
    }
  }, [api]);

  // Initial fetch whenever noteId changes
  useEffect(() => {
    backlinksReqIdRef.current += 1;
    if (!noteId) {
      setDetail(null);
      setBacklinks([]);
      setOutlinks([]);
      setLoading(false);
      return;
    }

    let cancelled = false;
    setLoading(true);
    setDetail(null);
    setBacklinks([]);
    setOutlinks([]);

    void api
      .getNote(noteId)
      .then((res) => {
        if (cancelled) return;
        setDetail(res);
        setBacklinks(res.backlinks ?? []);
        setOutlinks(res.outlinks ?? []);
        setLoading(false);
      })
      .catch(() => {
        if (cancelled) return;
        setDetail(null);
        setBacklinks([]);
        setOutlinks([]);
        setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [noteId, api]);

  // Live refresh when an EXTERNAL writer (CLI / MCP / QuickNote) modifies this note
  // OR when another note / folder updates link relationships (without disturbing editor focus!)
  useEffect(() => {
    if (!noteId || !lastEvent) return;

    if (lastEvent.entity === 'note' && lastEvent.id === noteId) {
      if (isRecentLocalNoteWrite(noteId)) return;

      let cancelled = false;
      void api
        .getNote(noteId)
        .then((res) => {
          if (cancelled) return;
          setDetail(res);
          setBacklinks(res.backlinks ?? []);
          setOutlinks(res.outlinks ?? []);
          setExternalVersion((v) => v + 1);
        })
        .catch(() => {
          // Note may have been deleted
        });

      return () => {
        cancelled = true;
      };
    }

    if (
      (lastEvent.entity === 'note' && lastEvent.id !== noteId) ||
      lastEvent.entity === 'folder' ||
      lastEvent.entity === 'workspace'
    ) {
      void refreshBacklinks();
    }
  }, [noteId, lastEvent, eventVersion, api, isRecentLocalNoteWrite, refreshBacklinks]);

  // Refresh backlinks quietly whenever workspace backlink_counts changes for this note
  useEffect(() => {
    if (!noteId) {
      prevCountRef.current = { noteId: null, count: undefined };
      return;
    }
    const prev = prevCountRef.current;
    if (prev.noteId !== noteId) {
      prevCountRef.current = { noteId, count: workspaceBacklinkCount };
      return;
    }
    if (workspaceBacklinkCount === undefined) return;
    if (prev.count === undefined) {
      prevCountRef.current = { noteId, count: workspaceBacklinkCount };
      return;
    }
    if (prev.count !== workspaceBacklinkCount) {
      prevCountRef.current = { noteId, count: workspaceBacklinkCount };
      void refreshBacklinks();
    }
  }, [noteId, workspaceBacklinkCount, refreshBacklinks]);

  const applyExternalDetail = useCallback((next: NoteDetail) => {
    setDetail(next);
    setBacklinks(next.backlinks ?? []);
    setOutlinks(next.outlinks ?? []);
    setExternalVersion((v) => v + 1);
  }, []);

  return {
    detail,
    setDetail,
    applyExternalDetail,
    backlinks,
    outlinks,
    refreshBacklinks,
    loading,
    externalVersion,
  };
}

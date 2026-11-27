import type { JSONContent } from '@tiptap/react';
import {
  ArrowUpRight,
  FileText,
  Folder,
  GripHorizontal,
  Hash,
  Maximize2,
  Minimize2,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { NoteDetail, UploadedBlobResponse } from '../core/types';
import { NoteEditor, type EditorContentChange, type UploadedBlobInfo } from '../editor';
import {
  resolveNoteCardAccent,
  type NoteCardElement,
  type WhiteboardNoteItem,
  type WhiteboardTheme,
} from './types';

export interface WhiteboardNoteCardProps {
  element: NoteCardElement;
  liveNote?: WhiteboardNoteItem;
  localExcerpt?: string;
  theme: WhiteboardTheme;
  zIndex: number;
  readOnly?: boolean;
  isInteracting?: boolean;
  allowInteractiveBody?: boolean;
  fetchNoteDetail?: (noteId: string) => Promise<NoteDetail | null>;
  onUpdateNoteContent?: (noteId: string, change: EditorContentChange) => void;
  onLocalExcerptUpdate?: (noteId: string, excerpt: string) => void;
  onUploadBlob?: (file: File | Blob) => Promise<UploadedBlobResponse>;
  getBlobUrl?: (sha256: string, opts?: { thumb?: 'w400' | 'w800' }) => string;
  onToggleDisplayMode: (elementId: string) => void;
  onOpenNote?: (noteId: string) => void | Promise<void>;
  onFocusSelect?: (elementId: string) => void;
}

function excerptToFallbackDoc(excerpt: string): JSONContent {
  const cleaned = (excerpt || '').trim();
  if (!cleaned) {
    return { type: 'doc', content: [{ type: 'paragraph' }] };
  }
  return {
    type: 'doc',
    content: cleaned.split('\n').map((line) =>
      line
        ? { type: 'paragraph', content: [{ type: 'text', text: line }] }
        : { type: 'paragraph' },
    ),
  };
}

export const WhiteboardNoteCard = memo(function WhiteboardNoteCard({
  element,
  liveNote,
  localExcerpt,
  theme,
  zIndex,
  readOnly = false,
  isInteracting = false,
  allowInteractiveBody = true,
  fetchNoteDetail,
  onUpdateNoteContent,
  onLocalExcerptUpdate,
  onUploadBlob,
  getBlobUrl,
  onToggleDisplayMode,
  onOpenNote,
  onFocusSelect,
}: WhiteboardNoteCardProps) {
  const isExpanded = element.displayMode === 'expanded';
  const title = liveNote?.title || element.title || '无标题';
  const folderPath = liveNote?.folderPath ?? element.folderPath ?? '';
  const excerpt = localExcerpt ?? liveNote?.excerpt ?? element.excerpt ?? '';
  const tags = liveNote?.tags ?? [];
  const visibleTags = tags.slice(0, 3);
  const extraTagCount = Math.max(0, tags.length - visibleTags.length);

  const noteAccent = resolveNoteCardAccent(element.strokeColor, theme);

  // On-demand NoteDetail loading when expanded
  const [loadedDetail, setLoadedDetail] = useState<NoteDetail | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);
  const [savingPulse, setSavingPulse] = useState(false);
  const savePulseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const fetchNoteDetailRef = useRef(fetchNoteDetail);
  fetchNoteDetailRef.current = fetchNoteDetail;

  useEffect(() => {
    if (!isExpanded) return;
    const fetcher = fetchNoteDetailRef.current;
    if (!fetcher) {
      setLoadedDetail(null);
      setLoadingDetail(false);
      setLoadFailed(false);
      return;
    }

    let active = true;
    setLoadingDetail(true);
    setLoadFailed(false);
    void fetcher(element.noteId)
      .then((detail) => {
        if (!active) return;
        setLoadedDetail(detail);
        setLoadFailed(detail === null);
        setLoadingDetail(false);
      })
      .catch(() => {
        if (!active) return;
        setLoadedDetail(null);
        setLoadFailed(true);
        setLoadingDetail(false);
      });

    return () => {
      active = false;
    };
  }, [isExpanded, element.noteId]);

  useEffect(() => {
    return () => {
      if (savePulseTimerRef.current !== null) {
        clearTimeout(savePulseTimerRef.current);
      }
    };
  }, []);

  const fallbackDoc = useMemo(
    () => excerptToFallbackDoc(excerpt),
    // Initialize fallback doc only when card switches noteId
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [element.noteId],
  );

  const handleEditorContentChange = useCallback(
    (change: EditorContentChange) => {
      onLocalExcerptUpdate?.(element.noteId, change.excerpt);
      onUpdateNoteContent?.(element.noteId, change);
      setSavingPulse(true);
      if (savePulseTimerRef.current !== null) {
        clearTimeout(savePulseTimerRef.current);
      }
      savePulseTimerRef.current = setTimeout(() => {
        setSavingPulse(false);
      }, 800);
    },
    [element.noteId, onLocalExcerptUpdate, onUpdateNoteContent],
  );

  const handleEditorUploadBlob = useMemo(() => {
    if (!onUploadBlob) return undefined;
    return async (file: File | Blob): Promise<UploadedBlobInfo> => {
      const res = await onUploadBlob(file);
      return {
        sha256: res.sha256,
        objectUrl: res.url,
        mimeType: res.mime_type,
        sizeBytes: res.size_bytes,
        width: res.width ?? null,
        height: res.height ?? null,
      };
    };
  }, [onUploadBlob]);

  const handleResolveBlobUrl = useMemo(() => {
    if (!getBlobUrl) return undefined;
    return async (
      sha256: string,
      opts?: { thumb?: 'w400' | 'w800' },
    ): Promise<string | null> => getBlobUrl(sha256, opts);
  }, [getBlobUrl]);

  const cardBg = theme === 'dark' ? '#232325' : '#ffffff';
  const cardBorder = noteAccent.isCustom
    ? `1.5px solid ${noteAccent.border}`
    : `1px solid ${noteAccent.border}`;

  const compactClampLines = Math.max(2, Math.min(8, Math.floor((element.height - 84) / 18)));

  return (
    <div
      data-wb-id={element.id}
      data-wb-notecard-mode={isExpanded ? 'expanded' : 'compact'}
      data-testid={`wb-notecard-${element.noteId}`}
      style={{
        position: 'absolute',
        left: element.x,
        top: element.y,
        width: element.width,
        height: element.height,
        zIndex,
        opacity: element.opacity,
        borderRadius: 12,
        backgroundColor: cardBg,
        border: cardBorder,
        boxShadow: 'var(--shadow-paper-card)',
      }}
      className={`flex flex-col overflow-hidden ${
        !isInteracting ? 'transition-[width,height] duration-150 ease-out' : ''
      }`}
    >
      {/* Header bar — acts as the drag handle for moving the NoteCard */}
      <div
        data-testid={`wb-notecard-header-${element.id}`}
        className={`flex shrink-0 items-center justify-between gap-2 ${
          isExpanded
            ? `${allowInteractiveBody ? 'pointer-events-auto cursor-grab active:cursor-grabbing' : 'pointer-events-none'} border-b border-[var(--border-faint)] bg-[var(--bg-subtle)]/55 px-3 py-2`
            : 'px-3.5 pt-3 pb-1'
        }`}
      >
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          {isExpanded && !readOnly && (
            <GripHorizontal
              className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)] opacity-60"
              aria-hidden="true"
            />
          )}
          <FileText
            className="h-3.5 w-3.5 shrink-0"
            style={{ color: noteAccent.accent }}
            strokeWidth={1.85}
            aria-hidden="true"
          />
          <span className="truncate text-[13.5px] font-semibold text-[var(--text-primary)]">
            {title}
          </span>
          {isExpanded && savingPulse && (
            <span
              className="ml-1 inline-flex shrink-0 items-center gap-1 text-[10px] text-[var(--text-muted)]"
              aria-live="polite"
            >
              <span className="h-1.5 w-1.5 rounded-full bg-amber-400 animate-pulse" />
              保存中
            </span>
          )}
        </div>

        {/* Action buttons: Expand/Collapse + Open full-screen note */}
        <div
          data-wb-overlay={allowInteractiveBody ? 'notecard-action' : undefined}
          onPointerDown={(ev) => {
            if (allowInteractiveBody) ev.stopPropagation();
          }}
          onDoubleClick={(ev) => {
            if (allowInteractiveBody) ev.stopPropagation();
          }}
          onContextMenu={(ev) => {
            if (allowInteractiveBody) ev.stopPropagation();
          }}
          className={`${allowInteractiveBody ? 'pointer-events-auto' : 'pointer-events-none'} flex shrink-0 items-center gap-0.5`}
        >
          {!readOnly && (
            <button
              type="button"
              data-testid={`wb-notecard-toggle-${element.id}`}
              title={isExpanded ? '收起为紧凑卡片' : '展开实时阅读与编辑'}
              aria-label={isExpanded ? `收起笔记卡片 ${title}` : `展开笔记卡片 ${title}`}
              aria-pressed={isExpanded}
              onPointerDown={(ev) => ev.stopPropagation()}
              onDoubleClick={(ev) => ev.stopPropagation()}
              onClick={(ev) => {
                ev.stopPropagation();
                onToggleDisplayMode(element.id);
              }}
              className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              {isExpanded ? (
                <Minimize2 className="h-3.5 w-3.5" />
              ) : (
                <Maximize2 className="h-3.5 w-3.5" />
              )}
            </button>
          )}

          {onOpenNote && (
            <button
              type="button"
              data-testid={`wb-notecard-jump-${element.noteId}`}
              title="全屏打开 Mote 笔记"
              aria-label={`打开笔记 ${title}`}
              onPointerDown={(ev) => ev.stopPropagation()}
              onDoubleClick={(ev) => ev.stopPropagation()}
              onClick={(ev) => {
                ev.stopPropagation();
                void onOpenNote(element.noteId);
              }}
              className="flex h-6 w-6 items-center justify-center rounded-[7px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--accent)]"
            >
              <ArrowUpRight className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
      </div>

      {/* Compact mode metadata & excerpt */}
      {!isExpanded ? (
        <div className="flex min-h-0 flex-1 flex-col px-3.5 pb-3 pt-1">
          {(folderPath || visibleTags.length > 0) && (
            <div className="mb-1.5 flex flex-wrap items-center gap-1">
              {folderPath && (
                <span className="inline-flex max-w-[140px] items-center gap-1 truncate rounded-[5px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                  <Folder className="h-2.5 w-2.5 shrink-0" />
                  <span className="truncate">{folderPath}</span>
                </span>
              )}
              {visibleTags.map((tag) => (
                <span
                  key={tag}
                  data-testid={`wb-notecard-tag-${tag}`}
                  className="inline-flex max-w-[92px] items-center gap-0.5 truncate rounded-full bg-[var(--accent-soft)] px-1.5 py-0.5 text-[10px] text-[var(--accent)]"
                >
                  <Hash className="h-2.5 w-2.5 shrink-0 opacity-75" />
                  <span className="truncate">{tag}</span>
                </span>
              ))}
              {extraTagCount > 0 && (
                <span className="text-[10px] text-[var(--text-muted)]">+{extraTagCount}</span>
              )}
            </div>
          )}

          {excerpt ? (
            <p
              className="overflow-hidden text-[11.5px] leading-relaxed text-[var(--text-secondary)]"
              style={{
                display: '-webkit-box',
                WebkitLineClamp: compactClampLines,
                WebkitBoxOrient: 'vertical',
              }}
            >
              {excerpt}
            </p>
          ) : (
            <p className="text-[11px] text-[var(--text-muted)]/70">
              点击右上角展开直接编辑，或双击打开笔记
            </p>
          )}
        </div>
      ) : (
        /* Expanded interactive mode: real scrollable <NoteEditor /> with strict event isolation */
        <div
          data-wb-overlay={allowInteractiveBody ? 'notecard-editor' : undefined}
          data-testid={`wb-notecard-editor-${element.noteId}`}
          onPointerDown={(ev) => {
            if (!allowInteractiveBody) return;
            ev.stopPropagation();
            onFocusSelect?.(element.id);
          }}
          onDoubleClick={(ev) => {
            if (allowInteractiveBody) ev.stopPropagation();
          }}
          onContextMenu={(ev) => {
            if (allowInteractiveBody) ev.stopPropagation();
          }}
          onWheel={(ev) => {
            if (!allowInteractiveBody) return;
            // Normal wheel scrolls note content; Cmd/Ctrl+wheel bubbles to canvas for zooming
            if (!ev.ctrlKey && !ev.metaKey) {
              ev.stopPropagation();
            }
          }}
          className={`${
            allowInteractiveBody
              ? 'pointer-events-auto select-text cursor-text'
              : 'pointer-events-none select-none'
          } flex min-h-0 flex-1 flex-col overflow-y-auto px-3.5 py-2.5 mote-scroll`}
        >
          {(folderPath || visibleTags.length > 0) && (
            <div className="mb-2 flex flex-wrap items-center gap-1 pb-1.5 border-b border-[var(--border-faint)]">
              {folderPath && (
                <span className="inline-flex max-w-[160px] items-center gap-1 truncate rounded-[5px] bg-[var(--bg-subtle)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                  <Folder className="h-2.5 w-2.5 shrink-0" />
                  <span className="truncate">{folderPath}</span>
                </span>
              )}
              {visibleTags.map((tag) => (
                <span
                  key={tag}
                  className="inline-flex max-w-[100px] items-center gap-0.5 truncate rounded-full bg-[var(--accent-soft)] px-1.5 py-0.5 text-[10px] text-[var(--accent)]"
                >
                  <Hash className="h-2.5 w-2.5 shrink-0 opacity-75" />
                  <span className="truncate">{tag}</span>
                </span>
              ))}
              {extraTagCount > 0 && (
                <span className="text-[10px] text-[var(--text-muted)]">+{extraTagCount}</span>
              )}
            </div>
          )}

          {loadingDetail ? (
            <div className="py-6 text-center text-xs text-[var(--text-muted)]">
              正在加载笔记内容…
            </div>
          ) : loadFailed ? (
            <div className="space-y-2 py-2">
              <p className="text-[11px] text-[var(--text-muted)]">
                暂无法加载完整笔记正文，以下为摘要预览：
              </p>
              <p className="whitespace-pre-wrap text-xs leading-relaxed text-[var(--text-secondary)]">
                {excerpt || '暂无内容'}
              </p>
            </div>
          ) : (
            <NoteEditor
              key={`${element.id}:${element.noteId}`}
              noteId={element.noteId}
              initialContent={loadedDetail ? loadedDetail.content_json : fallbackDoc}
              compact
              disableMobileBar
              showToc={false}
              readOnly={readOnly || Boolean(loadedDetail && loadedDetail.deleted_at !== null)}
              placeholder="在此直接编辑笔记内容…"
              className="wb-notecard-editor"
              onContentChange={handleEditorContentChange}
              onUploadBlob={handleEditorUploadBlob}
              resolveBlobUrl={handleResolveBlobUrl}
              onOpenNoteLink={
                onOpenNote
                  ? (target) => {
                      if (target.targetId) void onOpenNote(target.targetId);
                    }
                  : undefined
              }
            />
          )}
        </div>
      )}
    </div>
  );
});

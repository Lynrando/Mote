import {
  FolderInput,
  Hash,
  Menu,
  PanelLeftOpen,
  Pin,
  SendHorizontal,
  Sparkles,
  Table2,
  Trash2,
  X,
} from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import * as Y from 'yjs';
import { SYS_DEFAULT_DATABASE_ID, generateUUIDv7 } from '../core';
import { filterAndSortNotes, type FilterCondition, type NoteRecord, type ViewSort } from '../db';
import { NoteEditor, type EditorProjectionUpdate } from '../editor';
import { useMote } from '../hooks/moteContext';
import { useBlobHelpers, useBlobUrl } from '../hooks/useNoteSession';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { extractProjectionFromYDoc } from '../sync';
import {
  ActiveFilterBar,
  FilterToggleButton,
  SortControl,
  buildFilterFieldOptions,
} from './FilterSortBar';
import { PlacementPicker } from './PlacementPicker';
import { DRAG_MIME_NOTE } from './types';
import {
  extractHlcTimestamp,
  extractInlineHashtags,
  formatRelativeTime,
  getOptionBadgeClass,
} from './ui/utils';

interface InboxViewProps {
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  onExpandSidebar: () => void;
  onOpenMobileMenu: () => void;
  onOpenNote: (noteId: string) => void;
  focusComposerSignal?: number;
}

function InboxCoverThumb({ sha256 }: { sha256: string }) {
  const url = useBlobUrl(sha256, 'w400');
  if (!url) return null;
  return (
    <div className="ml-3 h-16 w-20 shrink-0 overflow-hidden rounded-lg bg-[var(--bg-subtle)]">
      <img src={url} alt="" className="h-full w-full object-cover" loading="lazy" />
    </div>
  );
}

interface DraftState {
  id: string;
  ydoc: Y.Doc;
}

export function InboxView({
  workspace,
  sidebarCollapsed,
  onExpandSidebar,
  onOpenMobileMenu,
  onOpenNote,
  focusComposerSignal = 0,
}: InboxViewProps) {
  const { services, pushToast } = useMote();
  const { repo, yjsManager } = services;
  const { onUploadBlob, resolveBlobUrl } = useBlobHelpers();

  const [draft, setDraft] = useState<DraftState>(() => ({
    id: generateUUIDv7(),
    ydoc: new Y.Doc(),
  }));
  const [composerKey, setComposerKey] = useState(0);
  const projectionRef = useRef<EditorProjectionUpdate>({
    plain_text: '',
    excerpt: '',
    cover_blob_hash: '',
    blob_hashes: [],
  });
  const [hasDraftContent, setHasDraftContent] = useState(false);
  const [draftTags, setDraftTags] = useState<string[]>([]);
  const [tagInputOpen, setTagInputOpen] = useState(false);
  const [tagInput, setTagInput] = useState('');
  const [saving, setSaving] = useState(false);

  // Filter & Sort state (hidden when empty)
  const [filterOpen, setFilterOpen] = useState(false);
  const [conditions, setConditions] = useState<FilterCondition[]>([]);
  const [sorts, setSorts] = useState<ViewSort[]>([{ field: 'updated_hlc', direction: 'desc' }]);

  const [movingNote, setMovingNote] = useState<NoteRecord | null>(null);

  // Clean up ephemeral Y.Doc on unmount
  const draftRef = useRef(draft);
  draftRef.current = draft;
  useEffect(() => {
    return () => {
      draftRef.current.ydoc.destroy();
    };
  }, []);

  // Immediately track draft content on every Yjs update (avoids waiting for editor projection debounce)
  useEffect(() => {
    const ydoc = draft.ydoc;
    const syncHasContent = () => {
      const yProj = extractProjectionFromYDoc(ydoc);
      const fallback = ydoc.getText('fallback').toString().trim();
      const hasAny =
        yProj.plainText.length > 0 ||
        yProj.coverBlobHash.length > 0 ||
        yProj.blobHashes.length > 0 ||
        fallback.length > 0;
      setHasDraftContent(hasAny);
    };
    ydoc.on('update', syncHasContent);
    return () => {
      ydoc.off('update', syncHasContent);
    };
  }, [draft.ydoc]);

  // Re-focus composer when requested by mobile FAB / shortcut
  const composerBoxRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (focusComposerSignal > 0 && composerBoxRef.current) {
      const editable = composerBoxRef.current.querySelector<HTMLElement>(
        'textarea, [contenteditable="true"]',
      );
      editable?.focus();
    }
  }, [focusComposerSignal]);

  const handleProjectionUpdate = useCallback((p: EditorProjectionUpdate) => {
    projectionRef.current = p;
    setHasDraftContent(
      p.plain_text.trim().length > 0 || Boolean(p.cover_blob_hash) || p.blob_hashes.length > 0,
    );
  }, []);

  const addDraftTag = (raw: string) => {
    const cleaned = raw.replace(/^#/, '').trim();
    if (!cleaned) return;
    setDraftTags((prev) =>
      prev.some((t) => t.toLowerCase() === cleaned.toLowerCase()) ? prev : [...prev, cleaned],
    );
    setTagInput('');
  };

  const handleSubmit = useCallback(async () => {
    if (saving) return;
    const currentDraft = draftRef.current;
    const proj = projectionRef.current;
    const liveYProj = extractProjectionFromYDoc(currentDraft.ydoc);
    const fallbackText = currentDraft.ydoc.getText('fallback').toString().trim();

    const effectiveText = (liveYProj.plainText || proj.plain_text || fallbackText).trim();
    const effectiveCover = proj.cover_blob_hash || liveYProj.coverBlobHash;
    const effectiveBlobs =
      proj.blob_hashes.length > 0 ? proj.blob_hashes : liveYProj.blobHashes;
    const effectiveExcerpt = (liveYProj.excerpt || proj.excerpt || effectiveText)
      .replace(/\s+/g, ' ')
      .trim()
      .slice(0, 200);

    if (!effectiveText && !effectiveCover && effectiveBlobs.length === 0) {
      return;
    }

    setSaving(true);
    try {
      const fullUpdate = Y.encodeStateAsUpdate(currentDraft.ydoc);
      const created = await repo.createNote({
        title: proj.title ?? '',
        plain_text: effectiveText,
        excerpt: effectiveExcerpt,
        cover_blob_hash: effectiveCover,
      });

      const inlineTags = extractInlineHashtags(effectiveText);
      const mergedTags = Array.from(
        new Map(
          [...draftTags, ...inlineTags].map((t) => [t.toLowerCase(), t]),
        ).values(),
      );
      for (const tag of mergedTags) {
        await repo.addNoteTag(created.id, tag);
      }

      if (fullUpdate.byteLength > 0) {
        const session = await yjsManager.openNote(created.id);
        try {
          Y.applyUpdate(session.ydoc, fullUpdate, 'local');
          session.updateProjection({
            title: proj.title ?? '',
            plain_text: effectiveText,
            excerpt: effectiveExcerpt,
            cover_blob_hash: effectiveCover,
            blob_hashes: effectiveBlobs,
          });
          await session.flush();
        } finally {
          await session.release();
        }
      }

      // Reset draft cleanly
      currentDraft.ydoc.destroy();
      projectionRef.current = {
        plain_text: '',
        excerpt: '',
        cover_blob_hash: '',
        blob_hashes: [],
      };
      setHasDraftContent(false);
      setDraftTags([]);
      setTagInput('');
      setTagInputOpen(false);
      setDraft({ id: generateUUIDv7(), ydoc: new Y.Doc() });
      setComposerKey((k) => k + 1);
    } finally {
      setSaving(false);
    }
  }, [saving, repo, yjsManager, draftTags]);

  const filterFields = useMemo(
    () => buildFilterFieldOptions(workspace.tagsDef, workspace.globalPropertyDefs),
    [workspace.tagsDef, workspace.globalPropertyDefs],
  );

  const inboxNotes = useMemo(
    () =>
      filterAndSortNotes(
        {
          notes: workspace.notes,
          propertyDefinitions: workspace.propertyDefinitions,
          propertyValues: workspace.propertyValues,
          folderTree: workspace.folderTree,
        },
        { scope: { kind: 'inbox' }, conditions },
        sorts,
      ),
    [
      workspace.notes,
      workspace.propertyDefinitions,
      workspace.propertyValues,
      workspace.folderTree,
      conditions,
      sorts,
    ],
  );

  const handleDeleteNote = async (note: NoteRecord) => {
    await repo.softDeleteNote(note.id);
    pushToast({
      tone: 'info',
      title: '已移至回收站',
      actionLabel: '撤销',
      onAction: () => {
        void repo.restoreNote(note.id);
      },
    });
  };

  return (
    <div className="flex h-full flex-col">
      {/* Single-row 48px quiet header */}
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-[var(--border-faint)] px-4 md:px-8">
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={onOpenMobileMenu}
            aria-label="打开菜单"
            className="rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] md:hidden"
          >
            <Menu className="h-4 w-4" />
          </button>
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="hidden rounded-md p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] md:inline-flex"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          <Sparkles className="h-4 w-4 text-amber-500" />
          <h1 className="text-sm font-semibold text-[var(--text-primary)]">随手记</h1>
          {workspace.counts.inbox > 0 && (
            <span className="text-xs tabular-nums text-[var(--text-muted)]">
              {workspace.counts.inbox}
            </span>
          )}
        </div>

        <div className="flex items-center gap-1">
          <FilterToggleButton
            activeCount={conditions.length}
            open={filterOpen}
            onToggle={() => setFilterOpen((v) => !v)}
          />
          <SortControl
            sorts={sorts}
            onChange={setSorts}
            extraProps={workspace.globalPropertyDefs}
          />
        </div>
      </header>

      <ActiveFilterBar
        open={filterOpen}
        conditions={conditions}
        fields={filterFields}
        onChange={setConditions}
        onCloseMobileSheet={() => setFilterOpen(false)}
      />

      {/* Scrollable paper area */}
      <div className="flex-1 overflow-y-auto px-4 pb-24 pt-5 mote-scroll md:px-8 md:pb-12">
        <div className="mx-auto w-full max-w-[720px]">
          {/* Sticky titleless quick-capture composer */}
          <div
            ref={composerBoxRef}
            data-testid="inbox-quick-capture"
            className="rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]/55 p-3.5 transition-colors focus-within:border-[var(--accent)]/50 focus-within:bg-[var(--bg-paper)] focus-within:shadow-sm"
          >
            <div className="mote-compact-editor min-h-[72px]">
              <NoteEditor
                key={composerKey}
                noteId={draft.id}
                ydoc={draft.ydoc}
                compact
                autoFocus
                placeholder="想到就记…（⌘Enter 立即保存）"
                onProjectionUpdate={handleProjectionUpdate}
                onUploadBlob={onUploadBlob}
                resolveBlobUrl={resolveBlobUrl}
                onSubmitShortcut={() => void handleSubmit()}
              />
            </div>

            {/* Quick #tag pills & submit bar */}
            <div className="mt-2 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--border-faint)] pt-2">
              <div className="flex flex-wrap items-center gap-1.5">
                {draftTags.map((tag) => (
                  <span
                    key={tag}
                    className="inline-flex items-center gap-1 rounded-full bg-[var(--accent-soft)] px-2 py-0.5 text-xs font-medium text-[var(--accent)]"
                  >
                    #{tag}
                    <button
                      type="button"
                      onClick={() => setDraftTags((prev) => prev.filter((t) => t !== tag))}
                      aria-label={`移除标签 ${tag}`}
                      className="opacity-70 hover:opacity-100"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                ))}

                {tagInputOpen ? (
                  <div className="inline-flex items-center gap-1">
                    <input
                      autoFocus
                      type="text"
                      value={tagInput}
                      onChange={(e) => setTagInput(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ',') {
                          e.preventDefault();
                          addDraftTag(tagInput);
                        } else if (e.key === 'Escape') {
                          setTagInputOpen(false);
                          setTagInput('');
                        }
                      }}
                      onBlur={() => {
                        if (tagInput.trim()) addDraftTag(tagInput);
                        setTagInputOpen(false);
                      }}
                      placeholder="输入标签回车…"
                      className="w-28 rounded-full border border-[var(--accent)] bg-[var(--bg-paper)] px-2.5 py-0.5 text-xs outline-none"
                    />
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={() => setTagInputOpen(true)}
                    className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                  >
                    <Hash className="h-3 w-3" />
                    标签
                  </button>
                )}

                {/* Quick suggestion chips from top existing tags */}
                {!tagInputOpen &&
                  workspace.tagOptions.slice(0, 4).map((opt) => {
                    const selected = draftTags.some(
                      (t) => t.toLowerCase() === opt.label.toLowerCase(),
                    );
                    if (selected) return null;
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        onClick={() => addDraftTag(opt.label)}
                        className="hidden rounded-full bg-[var(--bg-subtle)] px-2 py-0.5 text-[11px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] sm:inline-flex"
                      >
                        #{opt.label}
                      </button>
                    );
                  })}
              </div>

              <button
                type="button"
                disabled={!hasDraftContent || saving}
                onClick={() => void handleSubmit()}
                data-testid="inbox-save-btn"
                className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--text-primary)] px-3 py-1.5 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90 disabled:opacity-35"
              >
                <SendHorizontal className="h-3.5 w-3.5" />
                <span>保存</span>
              </button>
            </div>
          </div>

          {/* Chronological Inbox Card Stream */}
          <div className="mt-6 space-y-2.5" data-testid="inbox-stream">
            {inboxNotes.length === 0 ? (
              <div className="py-14 text-center">
                <p className="text-sm text-[var(--text-muted)]">
                  {conditions.length > 0
                    ? '没有符合当前筛选条件的随手记'
                    : '此刻安静如纸，在上方直接记下你的第一条想法吧'}
                </p>
              </div>
            ) : (
              inboxNotes.map((note) => {
                const tags = workspace.noteTagsMap.get(note.id) ?? [];
                const updatedMs = extractHlcTimestamp(note.updated_hlc, note.created_at);
                return (
                  <article
                    key={note.id}
                    draggable
                    onDragStart={(e) => {
                      e.dataTransfer.setData(DRAG_MIME_NOTE, note.id);
                      e.dataTransfer.effectAllowed = 'move';
                    }}
                    onClick={() => onOpenNote(note.id)}
                    data-testid={`inbox-card-${note.id}`}
                    className="group relative cursor-pointer rounded-xl border border-[var(--border-faint)] bg-[var(--bg-paper)] px-4 py-3.5 transition-all hover:border-[var(--border-subtle)] hover:bg-[var(--bg-sidebar)]/35"
                  >
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        {note.title && (
                          <h2 className="mb-1 flex items-center gap-1.5 truncate text-[15px] font-medium text-[var(--text-primary)]">
                            {note.pinned === 1 && (
                              <Pin className="h-3.5 w-3.5 shrink-0 text-amber-500" />
                            )}
                            <span className="truncate">{note.title}</span>
                          </h2>
                        )}
                        <p className="line-clamp-3 whitespace-pre-wrap text-sm leading-relaxed text-[var(--text-secondary)]">
                          {!note.title && note.pinned === 1 && (
                            <Pin className="mr-1 inline h-3.5 w-3.5 text-amber-500" />
                          )}
                          {note.excerpt || note.plain_text || (
                            <span className="italic text-[var(--text-muted)]">空白随手记</span>
                          )}
                        </p>
                      </div>

                      {note.cover_blob_hash && <InboxCoverThumb sha256={note.cover_blob_hash} />}
                    </div>

                    <div className="mt-2.5 flex items-center justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                        <span className="text-[11px] text-[var(--text-muted)]">
                          {formatRelativeTime(updatedMs)}
                        </span>
                        {tags.map((t) => (
                          <span
                            key={t.id}
                            className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${getOptionBadgeClass(t.color)}`}
                          >
                            #{t.label}
                          </span>
                        ))}
                      </div>

                      {/* Hover actions */}
                      <div
                        className="flex items-center gap-0.5 opacity-100 transition-opacity sm:opacity-0 sm:group-hover:opacity-100"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <button
                          type="button"
                          onClick={() => void repo.toggleNotePinned(note.id)}
                          title={note.pinned === 1 ? '取消置顶' : '置顶'}
                          aria-label={note.pinned === 1 ? '取消置顶' : '置顶'}
                          className={`rounded-md p-1.5 transition-colors hover:bg-[var(--bg-hover)] ${
                            note.pinned === 1
                              ? 'text-amber-500'
                              : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                          }`}
                        >
                          <Pin className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setMovingNote(note)}
                          title="移入目录"
                          aria-label="移入目录"
                          data-testid={`move-note-btn-${note.id}`}
                          className="rounded-md p-1.5 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                        >
                          <FolderInput className="h-3.5 w-3.5" />
                        </button>
                        {workspace.defaultDatabase && (
                          <button
                            type="button"
                            onClick={async () => {
                              await repo.moveNotePlacement(note.id, {
                                folder_id: null,
                                database_id: SYS_DEFAULT_DATABASE_ID,
                              });
                              pushToast({
                                tone: 'info',
                                title: `已移入「${workspace.defaultDatabase?.name ?? '数据表'}」`,
                              });
                            }}
                            title={`移入${workspace.defaultDatabase.name}`}
                            aria-label={`移入${workspace.defaultDatabase.name}`}
                            className="rounded-md p-1.5 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--accent)]"
                          >
                            <Table2 className="h-3.5 w-3.5" />
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => void handleDeleteNote(note)}
                          title="移至回收站"
                          aria-label="移至回收站"
                          className="rounded-md p-1.5 text-[var(--text-muted)] transition-colors hover:bg-rose-500/10 hover:text-rose-500"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  </article>
                );
              })
            )}
          </div>
        </div>
      </div>

      {movingNote && (
        <PlacementPicker
          note={movingNote}
          workspace={workspace}
          onMove={async (target) => {
            await repo.moveNotePlacement(movingNote.id, target);
            pushToast({ tone: 'info', title: '已移动笔记位置' });
          }}
          onCreateFolderAndMove={async (name) => {
            const folder = await repo.createFolder({ name });
            await repo.moveNotePlacement(movingNote.id, {
              folder_id: folder.id,
              database_id: null,
            });
            pushToast({ tone: 'success', title: `已移入新目录「${folder.name}」` });
          }}
          onClose={() => setMovingNote(null)}
        />
      )}
    </div>
  );
}

import {
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  Download,
  Folder,
  FolderInput,
  Hash,
  PanelLeftOpen,
  Pin,
  Plus,
  RotateCcw,
  Sparkles,
  Table2,
  Trash2,
  X,
} from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { SYS_DEFAULT_DATABASE_ID, SYS_PROP_TAGS_ID } from '../core';
import { coercePropertyValue, type PropertyDefinitionRecord } from '../db';
import { NoteEditor, type EditorProjectionUpdate, type SlashCommandEvent } from '../editor';
import { exportSingleNoteMarkdown } from '../export';
import { useMote } from '../hooks/moteContext';
import { useBlobHelpers, useNoteSession } from '../hooks/useNoteSession';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { PlacementPicker } from './PlacementPicker';
import { PropertySchemaModal } from './PropertySchemaModal';
import { PropertyValueCell } from './PropertyValueCell';
import { SyncIndicator } from './SyncIndicator';
import { downloadBlobFile, extractInlineHashtags, getOptionBadgeClass } from './ui/utils';

interface NoteCanvasProps {
  noteId: string;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  onExpandSidebar: () => void;
  onBack: () => void;
  onOpenSyncSettings: () => void;
}

export function NoteCanvas({
  noteId,
  workspace,
  sidebarCollapsed,
  onExpandSidebar,
  onBack,
  onOpenSyncSettings,
}: NoteCanvasProps) {
  const { services, pushToast } = useMote();
  const { repo } = services;
  const session = useNoteSession(noteId);
  const { onUploadBlob, resolveBlobUrl } = useBlobHelpers();

  const note = useMemo(
    () => workspace.notes.find((n) => n.id === noteId),
    [workspace.notes, noteId],
  );

  const [titleDraft, setTitleDraft] = useState(note?.title ?? '');
  const titleDebounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const titleEditingRef = useRef(false);

  // Sync remote/external title changes when not actively typing in title input
  useEffect(() => {
    if (!titleEditingRef.current) {
      setTitleDraft(note?.title ?? '');
    }
  }, [note?.title, noteId]);

  useEffect(() => {
    return () => {
      if (titleDebounceRef.current) clearTimeout(titleDebounceRef.current);
    };
  }, []);

  // Auto-fade topbar to 30% after 1.5s of continuous typing
  const [zenFaded, setZenFaded] = useState(false);
  const zenTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const lastActivityRef = useRef<number>(0);

  const markTypingActivity = useCallback(() => {
    const now = Date.now();
    if (lastActivityRef.current === 0) {
      lastActivityRef.current = now;
    }
    if (now - lastActivityRef.current >= 1500) {
      setZenFaded(true);
    } else if (!zenTimerRef.current) {
      zenTimerRef.current = setTimeout(() => {
        zenTimerRef.current = null;
        if (Date.now() - lastActivityRef.current >= 1400) {
          setZenFaded(true);
        }
      }, 1500);
    }
  }, []);

  const wakeTopbar = useCallback(() => {
    setZenFaded(false);
    lastActivityRef.current = 0;
    if (zenTimerRef.current) {
      clearTimeout(zenTimerRef.current);
      zenTimerRef.current = null;
    }
  }, []);

  useEffect(() => {
    return () => {
      if (zenTimerRef.current) clearTimeout(zenTimerRef.current);
    };
  }, []);

  // Property bar & popovers
  const [propsExpanded, setPropsExpanded] = useState(false);
  const [placementOpen, setPlacementOpen] = useState(false);
  const [globalSchemaOpen, setGlobalSchemaOpen] = useState(false);
  const [tagInputOpen, setTagInputOpen] = useState(false);
  const [tagDraft, setTagDraft] = useState('');
  const [addPropMenuOpen, setAddPropMenuOpen] = useState(false);
  const [explicitPropIds, setExplicitPropIds] = useState<Set<string>>(() => new Set());

  useEffect(() => {
    setPropsExpanded(false);
    setExplicitPropIds(new Set());
    setTagInputOpen(false);
    wakeTopbar();
  }, [noteId, wakeTopbar]);

  const isDatabaseNote = note?.database_id === SYS_DEFAULT_DATABASE_ID;
  const isDeleted = note ? note.deleted_at !== null : false;
  const noteTags = workspace.noteTagsMap.get(noteId) ?? [];
  const noteValMap = workspace.notePropValuesMap.get(noteId);

  const visibleProps = useMemo<PropertyDefinitionRecord[]>(() => {
    const list: PropertyDefinitionRecord[] = [];
    const seen = new Set<string>();

    if (isDatabaseNote) {
      for (const p of workspace.databasePropertyDefs) {
        list.push(p);
        seen.add(p.id);
      }
    }

    for (const p of workspace.globalPropertyDefs) {
      if (seen.has(p.id)) continue;
      const valRec = noteValMap?.get(p.id);
      const hasVal = valRec && valRec.deleted_at === null && (() => {
        const c = coercePropertyValue(valRec, p.type);
        if (c.value === null || c.value === '') return false;
        if (Array.isArray(c.value) && c.value.length === 0) return false;
        return true;
      })();
      if (hasVal || explicitPropIds.has(p.id)) {
        list.push(p);
        seen.add(p.id);
      }
    }

    return list;
  }, [
    isDatabaseNote,
    workspace.databasePropertyDefs,
    workspace.globalPropertyDefs,
    noteValMap,
    explicitPropIds,
  ]);

  const unattachedGlobalProps = useMemo(() => {
    const attachedIds = new Set(visibleProps.map((p) => p.id));
    return workspace.globalPropertyDefs.filter((p) => !attachedIds.has(p.id));
  }, [visibleProps, workspace.globalPropertyDefs]);

  const hasAnyMetadata =
    isDatabaseNote || noteTags.length > 0 || visibleProps.length > 0 || tagInputOpen;

  // Location breadcrumb label
  const locationInfo = useMemo(() => {
    if (!note) return { label: '随手记', kind: 'inbox' as const };
    if (note.database_id === SYS_DEFAULT_DATABASE_ID) {
      return { label: workspace.defaultDatabase?.name ?? '数据表', kind: 'database' as const };
    }
    const effFolderId = workspace.folderTree.resolveNoteFolder(note);
    if (effFolderId) {
      const ancNames = workspace.folderTree
        .ancestorIds(effFolderId)
        .map((id) => workspace.folderById.get(id)?.name)
        .filter((s): s is string => Boolean(s));
      const curName = workspace.folderById.get(effFolderId)?.name ?? '目录';
      return { label: [...ancNames, curName].join(' / '), kind: 'folder' as const };
    }
    return { label: '随手记', kind: 'inbox' as const };
  }, [note, workspace.defaultDatabase, workspace.folderTree, workspace.folderById]);

  const handleTitleChange = (nextTitle: string) => {
    titleEditingRef.current = true;
    setTitleDraft(nextTitle);
    markTypingActivity();
    if (titleDebounceRef.current) clearTimeout(titleDebounceRef.current);
    titleDebounceRef.current = setTimeout(() => {
      void repo.updateNoteTitle(noteId, nextTitle);
    }, 300);
  };

  const handleTitleBlur = () => {
    titleEditingRef.current = false;
    if (titleDebounceRef.current) {
      clearTimeout(titleDebounceRef.current);
      titleDebounceRef.current = null;
    }
    if (note && titleDraft !== note.title) {
      void repo.updateNoteTitle(noteId, titleDraft);
    }
  };

  const handleProjectionUpdate = useCallback(
    (projection: EditorProjectionUpdate) => {
      if (!session) return;
      session.updateProjection(projection);
      markTypingActivity();
    },
    [session, markTypingActivity],
  );

  const handleAddTag = async (raw: string) => {
    const cleaned = raw.replace(/^#/, '').trim();
    setTagDraft('');
    if (!cleaned) return;
    await repo.addNoteTag(noteId, cleaned);
  };

  const handleSlashCommand = useCallback(
    (ev: SlashCommandEvent) => {
      const cmd = ev.command.toLowerCase();
      if (cmd === 'tag' || cmd === 'tags') {
        setTagInputOpen(true);
      } else if (cmd === 'f' || cmd === 'folder' || cmd === 'move') {
        setPlacementOpen(true);
      } else if (cmd === 'db' || cmd === 'database') {
        void (async () => {
          if (!workspace.defaultDatabase) {
            await repo.enableDefaultDatabase();
          }
          await repo.moveNotePlacement(noteId, {
            folder_id: null,
            database_id: SYS_DEFAULT_DATABASE_ID,
          });
          pushToast({ tone: 'success', title: '已移入数据表' });
        })();
      } else if (cmd === 'prop' || cmd === 'property') {
        setPropsExpanded(true);
        setGlobalSchemaOpen(true);
      }
    },
    [noteId, repo, workspace.defaultDatabase, pushToast],
  );

  const handleExportMarkdown = async () => {
    if (session) {
      await session.flush();
    }
    const { filename, markdown } = await exportSingleNoteMarkdown(repo, noteId);
    downloadBlobFile(filename, markdown, 'text/markdown;charset=utf-8');
    pushToast({ tone: 'success', title: `已导出 ${filename}` });
  };

  const handleSyncInlineHashtags = async () => {
    if (!note) return;
    const inlineTags = extractInlineHashtags(note.plain_text);
    for (const t of inlineTags) {
      await repo.addNoteTag(noteId, t);
    }
  };

  if (!note) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-sm text-[var(--text-muted)]">
        <p>该笔记不存在或已被移除</p>
        <button
          type="button"
          onClick={onBack}
          className="rounded-lg bg-[var(--bg-subtle)] px-3 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          返回列表
        </button>
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col" onMouseMove={() => zenFaded && wakeTopbar()}>
      {/* Quiet Topbar — auto-fades to 30% after 1.5s continuous typing */}
      <header
        data-testid="note-canvas-topbar"
        onMouseEnter={wakeTopbar}
        onFocus={wakeTopbar}
        className={`flex h-12 shrink-0 items-center justify-between gap-2 px-4 transition-opacity duration-500 md:px-6 ${
          zenFaded ? 'opacity-30 hover:opacity-100 focus-within:opacity-100' : 'opacity-100'
        }`}
      >
        <div className="flex min-w-0 items-center gap-1.5">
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
          <button
            type="button"
            onClick={async () => {
              await handleSyncInlineHashtags();
              if (session) await session.flush();
              onBack();
            }}
            data-testid="canvas-back-btn"
            className="inline-flex items-center gap-1.5 rounded-lg px-2 py-1 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            {locationInfo.kind === 'database' ? (
              <Table2 className="h-3.5 w-3.5 text-[var(--text-muted)]" />
            ) : locationInfo.kind === 'folder' ? (
              <Folder className="h-3.5 w-3.5 text-[var(--text-muted)]" />
            ) : (
              <Sparkles className="h-3.5 w-3.5 text-amber-500" />
            )}
            <span className="max-w-[180px] truncate">{locationInfo.label}</span>
          </button>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {!isDeleted && (
            <>
              <button
                type="button"
                onClick={() => void repo.toggleNotePinned(noteId)}
                title={note.pinned === 1 ? '取消置顶' : '置顶'}
                aria-label={note.pinned === 1 ? '取消置顶' : '置顶'}
                className={`rounded-md p-1.5 transition-colors hover:bg-[var(--bg-hover)] ${
                  note.pinned === 1
                    ? 'text-amber-500'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                }`}
              >
                <Pin className="h-4 w-4" />
              </button>

              <button
                type="button"
                onClick={() => setPlacementOpen(true)}
                title="移入目录 / 数据表"
                aria-label="移入目录或数据表"
                data-testid="canvas-move-btn"
                className="rounded-md p-1.5 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <FolderInput className="h-4 w-4" />
              </button>

              <button
                type="button"
                onClick={() => void handleExportMarkdown()}
                title="导出单篇 Markdown"
                aria-label="导出单篇 Markdown"
                className="rounded-md p-1.5 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
              >
                <Download className="h-4 w-4" />
              </button>

              <button
                type="button"
                onClick={async () => {
                  await repo.softDeleteNote(noteId);
                  onBack();
                  pushToast({
                    tone: 'info',
                    title: '笔记已移至回收站',
                    actionLabel: '撤销',
                    onAction: () => void repo.restoreNote(noteId),
                  });
                }}
                title="移至回收站"
                aria-label="移至回收站"
                className="rounded-md p-1.5 text-[var(--text-muted)] transition-colors hover:bg-rose-500/10 hover:text-rose-500"
              >
                <Trash2 className="h-4 w-4" />
              </button>
            </>
          )}

          <div className="ml-1">
            <SyncIndicator
              pendingOutboxCount={workspace.pendingOutboxCount}
              pendingBlobCount={workspace.pendingBlobCount}
              onOpenSyncSettings={onOpenSyncSettings}
              align="right"
              placement="bottom"
              compact
            />
          </div>
        </div>
      </header>

      {/* Trash Read-Only Notice */}
      {isDeleted && (
        <div className="flex items-center justify-between border-y border-amber-500/20 bg-amber-500/10 px-4 py-2 text-xs text-amber-800 dark:text-amber-300 md:px-8">
          <span>该笔记位于回收站中（只读预览）</span>
          <button
            type="button"
            onClick={async () => {
              await repo.restoreNote(noteId);
              pushToast({ tone: 'success', title: '已从回收站还原笔记' });
            }}
            className="inline-flex items-center gap-1 rounded-md bg-amber-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-amber-700"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            还原此笔记
          </button>
        </div>
      )}

      {/* Centered Paper Canvas */}
      <div className="flex-1 overflow-y-auto px-5 pb-28 pt-6 mote-scroll md:px-10 md:pt-10">
        <div
          className="mx-auto w-full"
          style={{ maxWidth: 'var(--editor-max-width, 720px)' }}
        >
          {/* Title + Progressive Lightweight Property Header */}
          <div className="group/header mb-5">
            <input
              type="text"
              value={titleDraft}
              readOnly={isDeleted}
              onChange={(e) => handleTitleChange(e.target.value)}
              onBlur={handleTitleBlur}
              placeholder="无标题"
              aria-label="笔记标题"
              data-testid="canvas-title-input"
              className="w-full bg-transparent text-2xl font-semibold tracking-tight text-[var(--text-primary)] placeholder:text-[var(--text-muted)]/45 outline-none sm:text-3xl"
            />

            {/* Progressive Property Bar */}
            {!hasAnyMetadata ? (
              /* Zero-footprint ghost actions only visible on hover/focus */
              !isDeleted && (
                <div className="mt-1.5 flex h-6 items-center gap-3 text-xs text-[var(--text-muted)] opacity-0 transition-opacity group-hover/header:opacity-100 focus-within:opacity-100">
                  <button
                    type="button"
                    onClick={() => setTagInputOpen(true)}
                    className="inline-flex items-center gap-1 hover:text-[var(--text-primary)]"
                  >
                    <Hash className="h-3 w-3" />
                    添加标签
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      if (unattachedGlobalProps.length > 0) {
                        setPropsExpanded(true);
                        setAddPropMenuOpen(true);
                      } else {
                        setGlobalSchemaOpen(true);
                      }
                    }}
                    className="inline-flex items-center gap-1 hover:text-[var(--text-primary)]"
                  >
                    <Plus className="h-3 w-3" />
                    添加属性
                  </button>
                  <button
                    type="button"
                    onClick={() => setPlacementOpen(true)}
                    className="inline-flex items-center gap-1 hover:text-[var(--text-primary)]"
                  >
                    <FolderInput className="h-3 w-3" />
                    归入目录
                  </button>
                </div>
              )
            ) : !propsExpanded ? (
              /* Default collapsed 1-row capsule summary strip */
              <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
                {noteTags.map((tag) => (
                  <span
                    key={tag.id}
                    className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium ${getOptionBadgeClass(tag.color)}`}
                  >
                    #{tag.label}
                    {!isDeleted && (
                      <button
                        type="button"
                        onClick={() => void repo.removeNoteTag(noteId, tag.id)}
                        className="opacity-60 hover:opacity-100"
                        aria-label={`移除标签 ${tag.label}`}
                      >
                        <X className="h-3 w-3" />
                      </button>
                    )}
                  </span>
                ))}

                {visibleProps.map((prop) => (
                  <PropertyValueCell
                    key={prop.id}
                    noteId={noteId}
                    propDef={prop}
                    valueRecord={noteValMap?.get(prop.id)}
                    mode="capsule"
                    readOnly={isDeleted}
                  />
                ))}

                {tagInputOpen && !isDeleted && (
                  <input
                    autoFocus
                    type="text"
                    value={tagDraft}
                    onChange={(e) => setTagDraft(e.target.value)}
                    onBlur={() => {
                      if (tagDraft.trim()) void handleAddTag(tagDraft);
                      setTagInputOpen(false);
                    }}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ',') {
                        e.preventDefault();
                        void handleAddTag(tagDraft);
                      } else if (e.key === 'Escape') {
                        setTagInputOpen(false);
                        setTagDraft('');
                      }
                    }}
                    placeholder="输入 #标签 回车…"
                    className="w-28 rounded-full border border-[var(--accent)] bg-transparent px-2.5 py-0.5 text-xs outline-none"
                  />
                )}

                {!isDeleted && !tagInputOpen && (
                  <button
                    type="button"
                    onClick={() => setTagInputOpen(true)}
                    className="rounded-full px-2 py-0.5 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                  >
                    + #标签
                  </button>
                )}

                <button
                  type="button"
                  onClick={() => setPropsExpanded(true)}
                  className="inline-flex items-center gap-0.5 rounded-md px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <ChevronRight className="h-3 w-3" />
                  展开
                </button>
              </div>
            ) : (
              /* Expanded frameless key-value property list */
              <div className="mt-3 space-y-1.5 border-y border-[var(--border-faint)] py-3 text-xs">
                <div className="flex items-center justify-between pb-1">
                  <span className="text-[11px] font-medium text-[var(--text-muted)]">属性</span>
                  <button
                    type="button"
                    onClick={() => setPropsExpanded(false)}
                    className="inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                  >
                    <ChevronDown className="h-3 w-3" />
                    收起
                  </button>
                </div>

                {/* Tags row */}
                {workspace.tagsDef && (
                  <div className="grid grid-cols-[96px_1fr] items-center gap-2 py-0.5">
                    <span className="truncate text-[var(--text-muted)]">标签</span>
                    <PropertyValueCell
                      noteId={noteId}
                      propDef={workspace.tagsDef}
                      valueRecord={noteValMap?.get(SYS_PROP_TAGS_ID)}
                      mode="row"
                      readOnly={isDeleted}
                    />
                  </div>
                )}

                {visibleProps.map((prop) => (
                  <div key={prop.id} className="grid grid-cols-[96px_1fr] items-center gap-2 py-0.5">
                    <span className="truncate text-[var(--text-muted)]">{prop.name}</span>
                    <PropertyValueCell
                      noteId={noteId}
                      propDef={prop}
                      valueRecord={noteValMap?.get(prop.id)}
                      mode="row"
                      readOnly={isDeleted}
                    />
                  </div>
                ))}

                {!isDeleted && (
                  <div className="relative flex flex-wrap items-center gap-2 pt-1.5">
                    {unattachedGlobalProps.length > 0 && (
                      <div className="relative">
                        <button
                          type="button"
                          onClick={() => setAddPropMenuOpen((v) => !v)}
                          className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                        >
                          <Plus className="h-3 w-3" />
                          添加已有属性
                        </button>
                        {addPropMenuOpen && (
                          <div className="absolute left-0 top-full z-40 mt-1 w-44 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-1 shadow-lg">
                            {unattachedGlobalProps.map((p) => (
                              <button
                                key={p.id}
                                type="button"
                                onClick={() => {
                                  setExplicitPropIds((prev) => new Set(prev).add(p.id));
                                  setAddPropMenuOpen(false);
                                }}
                                className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                              >
                                <span className="truncate">{p.name}</span>
                              </button>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                    <button
                      type="button"
                      onClick={() => setGlobalSchemaOpen(true)}
                      className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                    >
                      <Plus className="h-3 w-3" />
                      新建全局属性
                    </button>
                  </div>
                )}
              </div>
            )}
          </div>

          {/* Rich Block Editor (lazy Y.Doc + RemoteUpdateQueue + CAS BlobStore) */}
          <div className="mote-editor-shell min-h-[52vh]">
            {session ? (
              <NoteEditor
                key={noteId}
                noteId={noteId}
                ydoc={session.ydoc}
                remoteUpdateQueue={session.remoteUpdateQueue}
                onProjectionUpdate={handleProjectionUpdate}
                onUploadBlob={onUploadBlob}
                resolveBlobUrl={resolveBlobUrl}
                onSlashCommand={handleSlashCommand}
                onEscape={wakeTopbar}
                readOnly={isDeleted}
                placeholder="开始写作… 输入 / 插入块"
              />
            ) : (
              <div className="py-8 text-sm text-[var(--text-muted)]">正在打开文档…</div>
            )}
          </div>
        </div>
      </div>

      {placementOpen && (
        <PlacementPicker
          note={note}
          workspace={workspace}
          onMove={async (target) => {
            await repo.moveNotePlacement(noteId, target);
            pushToast({ tone: 'info', title: '已移动笔记位置' });
          }}
          onCreateFolderAndMove={async (name) => {
            const folder = await repo.createFolder({ name });
            await repo.moveNotePlacement(noteId, { folder_id: folder.id, database_id: null });
            pushToast({ tone: 'success', title: `已移入新目录「${folder.name}」` });
          }}
          onClose={() => setPlacementOpen(false)}
        />
      )}

      {globalSchemaOpen && (
        <PropertySchemaModal
          databaseId={null}
          title="管理轻量全局属性"
          properties={workspace.globalPropertyDefs}
          onCreated={(def) => {
            setExplicitPropIds((prev) => new Set(prev).add(def.id));
            setPropsExpanded(true);
          }}
          onClose={() => setGlobalSchemaOpen(false)}
        />
      )}
    </div>
  );
}

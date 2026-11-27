import {
  ChevronRight,
  Download,
  FileCode2,
  FileImage,
  FilePlus2,
  PanelLeftOpen,
  Redo2,
  RotateCcw,
  Star,
  Trash2,
  Undo2,
} from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { PatchWhiteboardInput } from '../api/client';
import type { WhiteboardRecord } from '../core';
import { useMote } from '../hooks/moteContext';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import {
  WhiteboardCanvas,
  createEmptyScene,
  exportSceneAsPngFile,
  exportSceneAsSvgFile,
  normalizeScene,
  sceneToThumbnailSvg,
  type WhiteboardCanvasHandle,
  type WhiteboardScene,
} from '../whiteboard';
import type { NavTarget } from './types';
import { NavHistoryButtons, type NavHistoryButtonsProps } from './ui/NavHistoryButtons';
import { useWhiteboardNoteBridge } from './useWhiteboardNoteBridge';

const WHITEBOARD_SAVE_DEBOUNCE_MS = 600;

export interface WhiteboardWorkspaceViewProps {
  whiteboardId: string;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  historyControls?: NavHistoryButtonsProps;
  onExpandSidebar: () => void;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string) => void;
  onBack: () => void;
}

export function WhiteboardWorkspaceView({
  whiteboardId,
  workspace,
  sidebarCollapsed,
  historyControls,
  onExpandSidebar,
  onNavigate,
  onOpenNote,
  onBack,
}: WhiteboardWorkspaceViewProps) {
  const {
    api,
    isDesktop,
    refreshWorkspace,
    markLocalWhiteboardWrite,
    isRecentLocalWhiteboardWrite,
    lastEvent,
    eventVersion,
    pushToast,
  } = useMote();

  const [record, setRecord] = useState<WhiteboardRecord | null>(null);
  const [loading, setLoading] = useState(true);
  const [titleDraft, setTitleDraft] = useState('');
  const [saveState, setSaveState] = useState<'saved' | 'saving'>('saved');
  const [historyStatus, setHistoryStatus] = useState({ canUndo: false, canRedo: false });
  const [exportMenuOpen, setExportMenuOpen] = useState(false);
  const [externalScene, setExternalScene] = useState<WhiteboardScene | null>(null);
  const [externalVersion, setExternalVersion] = useState(0);

  const canvasRef = useRef<WhiteboardCanvasHandle>(null);
  const exportMenuRef = useRef<HTMLDivElement>(null);
  const titleEditingRef = useRef(false);

  const pendingPatchRef = useRef<PatchWhiteboardInput | null>(null);
  const pendingIdRef = useRef<string | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const activeIdRef = useRef(whiteboardId);
  activeIdRef.current = whiteboardId;

  const {
    noteItems,
    notesById,
    folders,
    folderNotesMap,
    fetchNoteDetail,
    onUpdateNoteContent,
    onCreateNoteForAttach,
    flushNoteSaves,
  } = useWhiteboardNoteBridge({
    workspace,
    defaultFolderId: record?.folder_id ?? null,
  });

  const flushSave = useCallback(async () => {
    if (saveTimerRef.current !== null) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
    const patch = pendingPatchRef.current;
    if (!patch) return;
    const targetId = pendingIdRef.current ?? activeIdRef.current;
    pendingPatchRef.current = null;
    pendingIdRef.current = null;

    markLocalWhiteboardWrite(targetId);
    try {
      const updated = await api.patchWhiteboard(targetId, patch);
      if (activeIdRef.current === targetId) {
        setRecord(updated);
        setSaveState('saved');
      }
      void refreshWorkspace();
    } catch {
      if (pendingIdRef.current === null || pendingIdRef.current === targetId) {
        pendingIdRef.current = targetId;
        pendingPatchRef.current = { ...patch, ...(pendingPatchRef.current ?? {}) };
      }
    }
  }, [api, markLocalWhiteboardWrite, refreshWorkspace]);

  const scheduleSave = useCallback(
    (patch: PatchWhiteboardInput, targetId: string = activeIdRef.current) => {
      pendingIdRef.current = targetId;
      pendingPatchRef.current = { ...(pendingPatchRef.current ?? {}), ...patch };
      setSaveState('saving');
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
      }
      saveTimerRef.current = setTimeout(() => {
        void flushSave();
      }, WHITEBOARD_SAVE_DEBOUNCE_MS);
    },
    [flushSave],
  );

  // Initial fetch on whiteboardId change
  useEffect(() => {
    let active = true;
    setLoading(true);
    setExportMenuOpen(false);
    titleEditingRef.current = false;
    void api
      .getWhiteboard(whiteboardId)
      .then((wb) => {
        if (!active) return;
        setRecord(wb);
        setTitleDraft(wb.title);
        setSaveState('saved');
        setLoading(false);
      })
      .catch(() => {
        if (active) {
          setRecord(null);
          setLoading(false);
        }
      });

    return () => {
      active = false;
    };
  }, [api, whiteboardId]);

  // Flush pending edits on switch, unmount, and window unload
  useEffect(() => {
    const onBeforeUnload = () => {
      void flushSave();
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('beforeunload', onBeforeUnload);
      void flushSave();
    };
  }, [whiteboardId, flushSave]);

  // External SSE update handling (ignores our own recent writes)
  useEffect(() => {
    if (!lastEvent || eventVersion === 0) return;
    if (lastEvent.entity !== 'whiteboard' || lastEvent.id !== whiteboardId) return;
    if (isRecentLocalWhiteboardWrite(whiteboardId)) return;

    let active = true;
    void api
      .getWhiteboard(whiteboardId)
      .then((wb) => {
        if (!active) return;
        setRecord(wb);
        if (!titleEditingRef.current) {
          setTitleDraft(wb.title);
        }
        setExternalScene(normalizeScene(wb.scene_json));
        setExternalVersion((v) => v + 1);
      })
      .catch(() => {
        // Ignore transient SSE refresh errors
      });
    return () => {
      active = false;
    };
  }, [api, whiteboardId, lastEvent, eventVersion, isRecentLocalWhiteboardWrite]);

  // Dismiss export dropdown on outside click
  useEffect(() => {
    if (!exportMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (exportMenuRef.current && !exportMenuRef.current.contains(e.target as Node)) {
        setExportMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [exportMenuOpen]);

  const initialScene = useMemo(
    () => (record ? normalizeScene(record.scene_json) : createEmptyScene()),
    [record?.id],
  );

  const handleSceneChange = useCallback(
    (scene: WhiteboardScene) => {
      const thumbnail_svg = sceneToThumbnailSvg(scene, notesById);
      scheduleSave(
        {
          scene_json: scene as unknown as Record<string, unknown>,
          thumbnail_svg,
        },
        whiteboardId,
      );
    },
    [notesById, scheduleSave, whiteboardId],
  );

  const handleTitleChange = (nextTitle: string) => {
    titleEditingRef.current = true;
    setTitleDraft(nextTitle);
    scheduleSave({ title: nextTitle }, whiteboardId);
  };

  const handleTitleBlur = () => {
    titleEditingRef.current = false;
    if (pendingPatchRef.current?.title !== undefined) {
      void flushSave();
    }
  };

  const handleTogglePin = async () => {
    if (!record) return;
    markLocalWhiteboardWrite(whiteboardId);
    const updated = await api.patchWhiteboard(whiteboardId, { pinned: !record.pinned });
    setRecord(updated);
    await refreshWorkspace();
  };

  const handleDelete = async () => {
    await Promise.all([flushSave(), flushNoteSaves()]);
    await api.deleteWhiteboard(whiteboardId);
    await refreshWorkspace();
    onBack();
    pushToast({
      tone: 'info',
      title: '白板已移至回收站',
      actionLabel: '撤销',
      onAction: () => void api.restoreWhiteboard(whiteboardId).then(() => refreshWorkspace()),
    });
  };

  const handleOpenNoteFromCard = useCallback(
    async (targetNoteId: string) => {
      await Promise.all([flushSave(), flushNoteSaves()]);
      onOpenNote(targetNoteId);
    },
    [flushSave, flushNoteSaves, onOpenNote],
  );

  const currentTheme =
    typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
      ? 'dark'
      : 'light';

  const handleExportSvg = () => {
    setExportMenuOpen(false);
    const scene = canvasRef.current?.getScene() ?? initialScene;
    exportSceneAsSvgFile(scene, titleDraft || record?.title || '未命名白板', {
      theme: currentTheme,
      notesById,
    });
    pushToast({ tone: 'success', title: '已导出 SVG 矢量图' });
  };

  const handleExportPng = async () => {
    setExportMenuOpen(false);
    const scene = canvasRef.current?.getScene() ?? initialScene;
    const ok = await exportSceneAsPngFile(scene, titleDraft || record?.title || '未命名白板', {
      theme: currentTheme,
      notesById,
    });
    if (ok) {
      pushToast({ tone: 'success', title: '已导出 2× Retina PNG' });
    } else {
      pushToast({ tone: 'warning', title: '导出 PNG 失败，请尝试导出 SVG' });
    }
  };

  const isDeleted = record ? record.deleted_at !== null : false;

  if (!loading && !record) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-sm text-[var(--text-muted)]">
        <p>该白板不存在或已被清除</p>
        <button
          type="button"
          onClick={onBack}
          className="rounded-[10px] bg-[var(--bg-subtle)] px-3.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          返回白板画廊
        </button>
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col overflow-hidden" data-testid="whiteboard-workspace-view">
      {/* Quiet Frameless Topbar */}
      <header
        className={`flex shrink-0 items-center justify-between gap-2 border-b border-[var(--border-faint)] bg-[var(--bg-paper)] px-4 ${
          isDesktop ? 'mote-drag-region h-12 pt-1.5' : 'h-12'
        }`}
      >
        <div className="mote-no-drag flex min-w-0 flex-1 items-center gap-1 text-xs">
          {sidebarCollapsed && (
            <button
              type="button"
              onClick={onExpandSidebar}
              title="展开侧栏 (⌘\)"
              aria-label="展开侧栏"
              className="flex h-7 w-7 shrink-0 items-center justify-center rounded-[8px] text-[var(--icon-primary)] opacity-70 hover:bg-[var(--bg-hover)] hover:opacity-100"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          )}
          {historyControls && <NavHistoryButtons {...historyControls} />}

          <button
            type="button"
            onClick={async () => {
              await Promise.all([flushSave(), flushNoteSaves()]);
              onNavigate({ kind: 'whiteboards' });
            }}
            className="shrink-0 rounded-[6px] px-1.5 py-1 text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            白板
          </button>
          <ChevronRight className="h-3 w-3 shrink-0 text-[var(--text-muted)] opacity-60" />

          <input
            type="text"
            value={titleDraft}
            readOnly={isDeleted}
            onChange={(e) => handleTitleChange(e.target.value)}
            onBlur={handleTitleBlur}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.currentTarget.blur();
              }
            }}
            placeholder="未命名白板"
            aria-label="白板标题"
            data-testid="whiteboard-title-input"
            className="min-w-0 max-w-[320px] flex-1 rounded-[7px] bg-transparent px-1.5 py-1 text-[13.5px] font-medium text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none focus:bg-[var(--bg-subtle)]"
          />
        </div>

        {/* Right Controls */}
        <div className="mote-no-drag flex shrink-0 items-center gap-1">
          {!isDeleted && (
            <>
              {/* Prominent Quiet Attach Note Entry */}
              <button
                type="button"
                onClick={() => canvasRef.current?.openNotePicker()}
                title="附加笔记到白板 (N)"
                aria-label="附加笔记"
                data-testid="wb-attach-note-btn"
                className="mr-1 inline-flex h-7 items-center gap-1.5 rounded-[8px] bg-[var(--bg-subtle)] px-2.5 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--bg-hover)] mote-frame"
              >
                <FilePlus2 className="h-3.5 w-3.5 text-[var(--accent)]" strokeWidth={1.8} />
                <span>附加笔记</span>
              </button>

              {/* Undo / Redo */}
              <button
                type="button"
                disabled={!historyStatus.canUndo}
                onClick={() => canvasRef.current?.undo()}
                title="撤销 (⌘Z)"
                aria-label="撤销"
                data-testid="wb-undo-btn"
                className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-30"
              >
                <Undo2 className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                disabled={!historyStatus.canRedo}
                onClick={() => canvasRef.current?.redo()}
                title="重做 (⌘⇧Z)"
                aria-label="重做"
                data-testid="wb-redo-btn"
                className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] disabled:opacity-30"
              >
                <Redo2 className="h-3.5 w-3.5" />
              </button>

              {/* Save status micro-dot */}
              <span
                title={saveState === 'saving' ? '正在保存…' : '已自动保存'}
                aria-label={saveState === 'saving' ? '正在保存' : '已自动保存'}
                className="mx-1 inline-flex items-center gap-1 text-[11px] text-[var(--text-muted)]"
              >
                <span
                  className={`h-1.5 w-1.5 rounded-full transition-colors ${
                    saveState === 'saving' ? 'bg-amber-400 animate-pulse' : 'bg-emerald-500/75'
                  }`}
                />
                <span className="hidden sm:inline">
                  {saveState === 'saving' ? '保存中' : '已保存'}
                </span>
              </span>

              {/* Pin Star */}
              {record && (
                <button
                  type="button"
                  onClick={() => void handleTogglePin()}
                  title={record.pinned ? '取消置顶' : '置顶白板'}
                  aria-label={record.pinned ? '取消置顶' : '置顶白板'}
                  data-testid="wb-pin-btn"
                  className={`flex h-7 w-7 items-center justify-center rounded-[8px] transition-colors hover:bg-[var(--bg-hover)] ${
                    record.pinned
                      ? 'text-[var(--accent)]'
                      : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  <Star className={`h-4 w-4 ${record.pinned ? 'fill-current' : ''}`} strokeWidth={1.7} />
                </button>
              )}

              {/* Export Dropdown */}
              <div ref={exportMenuRef} className="relative">
                <button
                  type="button"
                  onClick={() => setExportMenuOpen((v) => !v)}
                  title="导出白板"
                  aria-label="导出白板"
                  data-testid="wb-export-btn"
                  className="inline-flex h-7 items-center gap-1 rounded-[8px] px-2 text-xs text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <Download className="h-3.5 w-3.5" />
                  <span className="hidden sm:inline">导出</span>
                </button>
                {exportMenuOpen && (
                  <div
                    role="menu"
                    className="mote-popover absolute right-0 top-full z-50 mt-1.5 w-44 rounded-[12px] p-1 text-xs"
                  >
                    <button
                      type="button"
                      role="menuitem"
                      data-testid="wb-export-svg-btn"
                      onClick={handleExportSvg}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <FileCode2 className="h-3.5 w-3.5 opacity-65" />
                      导出 SVG 矢量图
                    </button>
                    <button
                      type="button"
                      role="menuitem"
                      data-testid="wb-export-png-btn"
                      onClick={() => void handleExportPng()}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <FileImage className="h-3.5 w-3.5 opacity-65" />
                      导出 PNG (2× 高清)
                    </button>
                  </div>
                )}
              </div>

              {/* Delete */}
              <button
                type="button"
                onClick={() => void handleDelete()}
                title="移至回收站"
                aria-label="删除白板"
                data-testid="wb-delete-btn"
                className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--text-muted)] transition-colors hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
              >
                <Trash2 className="h-3.5 w-3.5" />
              </button>
            </>
          )}
        </div>
      </header>

      {/* Trash Read-Only Banner */}
      {isDeleted && (
        <div className="mx-4 mt-2 flex items-center justify-between rounded-[12px] bg-[var(--bg-subtle)] px-4 py-2 text-xs text-[var(--text-secondary)]">
          <span>该白板位于回收站中（只读预览）</span>
          <button
            type="button"
            onClick={async () => {
              const restored = await api.restoreWhiteboard(whiteboardId);
              setRecord(restored);
              await refreshWorkspace();
              pushToast({ tone: 'success', title: '已从回收站还原白板' });
            }}
            className="inline-flex items-center gap-1 rounded-[8px] bg-[var(--text-primary)] px-2.5 py-1 text-xs font-medium text-[var(--bg-paper)] hover:opacity-90"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            还原白板
          </button>
        </div>
      )}

      {/* Full-bleed Infinite Canvas */}
      <div className="relative min-h-0 flex-1">
        {loading ? (
          <div className="flex h-full items-center justify-center text-xs text-[var(--text-muted)]">
            正在加载白板…
          </div>
        ) : (
          <WhiteboardCanvas
            ref={canvasRef}
            whiteboardId={whiteboardId}
            initialScene={initialScene}
            externalScene={externalScene}
            externalVersion={externalVersion}
            notes={noteItems}
            folders={folders}
            folderNotesMap={folderNotesMap}
            attachedNoteIds={record?.attached_note_ids}
            readOnly={isDeleted}
            onSceneChange={handleSceneChange}
            onHistoryChange={setHistoryStatus}
            onUploadBlob={(file) => api.uploadBlob(file)}
            getBlobUrl={(sha, opts) => api.getBlobUrl(sha, opts)}
            onOpenNote={handleOpenNoteFromCard}
            fetchNoteDetail={fetchNoteDetail}
            onUpdateNoteContent={onUpdateNoteContent}
            onCreateNoteForAttach={onCreateNoteForAttach}
            onNotify={(message, tone) => pushToast({ tone: tone ?? 'info', title: message })}
          />
        )}
      </div>
    </div>
  );
}

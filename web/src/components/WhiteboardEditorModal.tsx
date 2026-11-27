import { Check, Download, FileCode2, FileImage, FilePlus2, Redo2, Undo2, X } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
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
import { useWhiteboardNoteBridge } from './useWhiteboardNoteBridge';

const MODAL_SAVE_DEBOUNCE_MS = 600;

export interface WhiteboardEditorModalProps {
  whiteboardId: string | null;
  initialTitle?: string;
  workspace: WorkspaceData;
  readOnly?: boolean;
  onTitleChange?: (nextTitle: string) => void;
  onSaved?: (record: WhiteboardRecord) => void;
  onOpenNote?: (noteId: string) => void;
  onClose: () => void;
}

export function WhiteboardEditorModal({
  whiteboardId,
  initialTitle,
  workspace,
  readOnly = false,
  onTitleChange,
  onSaved,
  onOpenNote,
  onClose,
}: WhiteboardEditorModalProps) {
  const { api, refreshWorkspace, markLocalWhiteboardWrite, pushToast } = useMote();

  const [loadedScene, setLoadedScene] = useState<WhiteboardScene>(() => createEmptyScene());
  const [attachedNoteIds, setAttachedNoteIds] = useState<string[]>([]);
  const [loading, setLoading] = useState<boolean>(() => Boolean(whiteboardId));
  const [titleDraft, setTitleDraft] = useState(initialTitle ?? '');
  const [saveState, setSaveState] = useState<'saved' | 'saving'>('saved');
  const [historyStatus, setHistoryStatus] = useState({ canUndo: false, canRedo: false });
  const [exportOpen, setExportOpen] = useState(false);

  const canvasRef = useRef<WhiteboardCanvasHandle>(null);
  const exportRef = useRef<HTMLDivElement>(null);
  const pendingPatchRef = useRef<PatchWhiteboardInput | null>(null);
  const pendingIdRef = useRef<string | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const activeIdRef = useRef<string | null>(whiteboardId);
  activeIdRef.current = whiteboardId;

  // Keep parent callbacks & initialTitle in refs so parent re-renders NEVER reload or unmount WhiteboardCanvas
  const initialTitleRef = useRef(initialTitle);
  initialTitleRef.current = initialTitle;
  const onTitleChangeRef = useRef(onTitleChange);
  onTitleChangeRef.current = onTitleChange;
  const onSavedRef = useRef(onSaved);
  onSavedRef.current = onSaved;
  const onOpenNoteRef = useRef(onOpenNote);
  onOpenNoteRef.current = onOpenNote;
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const {
    noteItems,
    notesById,
    folders,
    folderNotesMap,
    fetchNoteDetail,
    onUpdateNoteContent,
    onCreateNoteForAttach,
    flushNoteSaves,
  } = useWhiteboardNoteBridge({ workspace });

  const flushNoteSavesRef = useRef(flushNoteSaves);
  flushNoteSavesRef.current = flushNoteSaves;

  const flushSave = useCallback(async () => {
    if (saveTimerRef.current !== null) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
    const targetId = pendingIdRef.current ?? activeIdRef.current;
    const patch = pendingPatchRef.current;
    if (!targetId || !patch) return;
    pendingPatchRef.current = null;
    pendingIdRef.current = null;

    markLocalWhiteboardWrite(targetId);
    try {
      const updated = await api.patchWhiteboard(targetId, patch);
      if (activeIdRef.current === targetId) {
        setSaveState('saved');
      }
      onSavedRef.current?.(updated);
      void refreshWorkspace();
    } catch {
      if (pendingIdRef.current === null || pendingIdRef.current === targetId) {
        pendingIdRef.current = targetId;
        pendingPatchRef.current = { ...patch, ...(pendingPatchRef.current ?? {}) };
      }
    }
  }, [api, markLocalWhiteboardWrite, refreshWorkspace]);

  const flushSaveRef = useRef(flushSave);
  flushSaveRef.current = flushSave;

  const scheduleSave = useCallback(
    (patch: PatchWhiteboardInput) => {
      const targetId = activeIdRef.current;
      if (!targetId) return;
      pendingIdRef.current = targetId;
      pendingPatchRef.current = { ...(pendingPatchRef.current ?? {}), ...patch };
      setSaveState('saving');
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
      }
      saveTimerRef.current = setTimeout(() => {
        void flushSaveRef.current();
      }, MODAL_SAVE_DEBOUNCE_MS);
    },
    [],
  );

  // Load scene strictly on whiteboardId mount/switch — never on parent re-render or autosave
  useEffect(() => {
    if (!whiteboardId) {
      setLoadedScene(createEmptyScene());
      setLoading(false);
      return;
    }
    let active = true;
    setLoading(true);
    setExportOpen(false);
    setTitleDraft(initialTitleRef.current ?? '');
    void api
      .getWhiteboard(whiteboardId)
      .then((wb) => {
        if (!active) return;
        setLoadedScene(normalizeScene(wb.scene_json));
        setAttachedNoteIds(wb.attached_note_ids ?? []);
        setTitleDraft(wb.title || initialTitleRef.current || '未命名白板');
        setSaveState('saved');
        setLoading(false);
      })
      .catch(() => {
        if (active) {
          setLoadedScene(createEmptyScene());
          setLoading(false);
        }
      });

    return () => {
      active = false;
      void flushSaveRef.current();
    };
  }, [api, whiteboardId]);

  // Flush pending edits on browser unload
  useEffect(() => {
    const onBeforeUnload = () => {
      void flushSaveRef.current();
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('beforeunload', onBeforeUnload);
    };
  }, []);

  useEffect(() => {
    if (!exportOpen) return;
    const onDown = (e: MouseEvent) => {
      if (exportRef.current && !exportRef.current.contains(e.target as Node)) {
        setExportOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [exportOpen]);

  const handleClose = useCallback(async () => {
    await Promise.all([flushSaveRef.current(), flushNoteSavesRef.current()]);
    onCloseRef.current();
  }, []);

  const initialScene = loadedScene;

  const handleSceneChange = useCallback(
    (scene: WhiteboardScene) => {
      const thumbnail_svg = sceneToThumbnailSvg(scene, notesById);
      scheduleSave({
        scene_json: scene as unknown as Record<string, unknown>,
        thumbnail_svg,
      });
    },
    [notesById, scheduleSave],
  );

  if (!whiteboardId) return null;

  const currentTheme =
    typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
      ? 'dark'
      : 'light';

  return (
    <div
      data-testid="whiteboard-editor-modal"
      className="fixed inset-0 z-50 flex flex-col bg-[var(--bg-paper)] text-[var(--text-primary)]"
      role="dialog"
      aria-modal="true"
      aria-label="编辑内嵌白板"
    >
      <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-[var(--border-faint)] bg-[var(--bg-paper)] px-4">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <input
            type="text"
            value={titleDraft}
            readOnly={readOnly}
            onChange={(e) => {
              const next = e.target.value;
              setTitleDraft(next);
              onTitleChangeRef.current?.(next);
              scheduleSave({ title: next });
            }}
            onBlur={() => void flushSaveRef.current()}
            placeholder="未命名白板"
            aria-label="内嵌白板标题"
            data-testid="embedded-wb-modal-title"
            className="min-w-0 max-w-[300px] flex-1 rounded-[7px] bg-transparent px-2 py-1 text-sm font-medium text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none focus:bg-[var(--bg-subtle)]"
          />
          <span className="inline-flex items-center gap-1 text-[11px] text-[var(--text-muted)]">
            <span
              className={`h-1.5 w-1.5 rounded-full ${
                saveState === 'saving' ? 'bg-amber-400 animate-pulse' : 'bg-emerald-500/75'
              }`}
            />
            <span>{saveState === 'saving' ? '保存中…' : '已同步'}</span>
          </span>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {!readOnly && (
            <>
              <button
                type="button"
                onClick={() => canvasRef.current?.openNotePicker()}
                title="附加笔记到白板 (N)"
                aria-label="附加笔记"
                data-testid="wb-modal-attach-note-btn"
                className="mr-1 inline-flex h-7 items-center gap-1.5 rounded-[8px] bg-[var(--bg-subtle)] px-2.5 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--bg-hover)] mote-frame"
              >
                <FilePlus2 className="h-3.5 w-3.5 text-[var(--accent)]" strokeWidth={1.8} />
                <span>附加笔记</span>
              </button>
              <button
                type="button"
                disabled={!historyStatus.canUndo}
                onClick={() => canvasRef.current?.undo()}
                title="撤销 (⌘Z)"
                aria-label="撤销"
                className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] disabled:opacity-30"
              >
                <Undo2 className="h-3.5 w-3.5" />
              </button>
              <button
                type="button"
                disabled={!historyStatus.canRedo}
                onClick={() => canvasRef.current?.redo()}
                title="重做 (⌘⇧Z)"
                aria-label="重做"
                className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] disabled:opacity-30"
              >
                <Redo2 className="h-3.5 w-3.5" />
              </button>
            </>
          )}

          <div ref={exportRef} className="relative">
            <button
              type="button"
              onClick={() => setExportOpen((v) => !v)}
              className="inline-flex h-7 items-center gap-1 rounded-[8px] px-2 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
            >
              <Download className="h-3.5 w-3.5" />
              <span>导出</span>
            </button>
            {exportOpen && (
              <div
                role="menu"
                className="mote-popover absolute right-0 top-full z-50 mt-1.5 w-44 rounded-[12px] p-1 text-xs"
              >
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setExportOpen(false);
                    const scene = canvasRef.current?.getScene() ?? initialScene;
                    exportSceneAsSvgFile(scene, titleDraft || '未命名白板', {
                      theme: currentTheme,
                      notesById,
                    });
                    pushToast({ tone: 'success', title: '已导出 SVG' });
                  }}
                  className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <FileCode2 className="h-3.5 w-3.5 opacity-65" />
                  导出 SVG 矢量图
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={async () => {
                    setExportOpen(false);
                    const scene = canvasRef.current?.getScene() ?? initialScene;
                    const ok = await exportSceneAsPngFile(scene, titleDraft || '未命名白板', {
                      theme: currentTheme,
                      notesById,
                    });
                    pushToast({
                      tone: ok ? 'success' : 'warning',
                      title: ok ? '已导出 PNG (2×)' : '导出 PNG 失败',
                    });
                  }}
                  className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                >
                  <FileImage className="h-3.5 w-3.5 opacity-65" />
                  导出 PNG (2× 高清)
                </button>
              </div>
            )}
          </div>

          <button
            type="button"
            data-testid="embedded-wb-modal-done-btn"
            onClick={() => void handleClose()}
            className="ml-1 inline-flex h-7 items-center gap-1 rounded-[8px] bg-[var(--text-primary)] px-3 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90"
          >
            <Check className="h-3.5 w-3.5" />
            <span>完成</span>
          </button>

          <button
            type="button"
            aria-label="关闭白板浮层"
            onClick={() => void handleClose()}
            className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </header>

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
            notes={noteItems}
            folders={folders}
            folderNotesMap={folderNotesMap}
            attachedNoteIds={attachedNoteIds}
            readOnly={readOnly}
            onSceneChange={handleSceneChange}
            onHistoryChange={setHistoryStatus}
            onUploadBlob={(file) => api.uploadBlob(file)}
            getBlobUrl={(sha, opts) => api.getBlobUrl(sha, opts)}
            fetchNoteDetail={fetchNoteDetail}
            onUpdateNoteContent={onUpdateNoteContent}
            onCreateNoteForAttach={onCreateNoteForAttach}
            onOpenNote={
              onOpenNote
                ? async (targetNoteId) => {
                    await Promise.all([flushSaveRef.current(), flushNoteSavesRef.current()]);
                    onCloseRef.current();
                    onOpenNoteRef.current?.(targetNoteId);
                  }
                : undefined
            }
            onNotify={(message, tone) => pushToast({ tone: tone ?? 'info', title: message })}
          />
        )}
      </div>
    </div>
  );
}

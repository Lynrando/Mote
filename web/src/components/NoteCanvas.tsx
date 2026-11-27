import {
  Check,
  ChevronDown,
  ChevronRight,
  Download,
  FolderInput,
  Hash,
  History,
  LayoutTemplate,
  Link2,
  Maximize2,
  Minimize2,
  MoreHorizontal,
  MoveHorizontal,
  PanelLeftOpen,
  PenTool,
  Plus,
  RotateCcw,
  SlidersHorizontal,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { PatchNoteInput } from '../api/client';
import {
  SYS_DEFAULT_DATABASE_ID,
  SYS_PROP_TAGS_ID,
  coercePropertyValue,
  expandTemplateContentJson,
  type BacklinkItem,
  type NoteDetail,
  type PropertyDefinitionRecord,
} from '../core';
import {
  NoteEditor,
  docToMarkdown,
  parseWikiLinkRaw,
  resolveLinkableNote,
  type EditorContentChange,
  type EditorTemplateSummary,
  type EmbeddedWhiteboardPreview,
  type LinkableNoteItem,
  type NoteLinkTarget,
  type SlashCommandEvent,
  type UploadedBlobInfo,
} from '../editor';
import { exportSceneAsSvgFile, normalizeScene } from '../whiteboard';
import { useMote } from '../hooks/moteContext';
import { useBlobHelpers, useNoteDetail } from '../hooks/useNoteSession';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { BacklinksSection } from './BacklinksSection';
import { PlacementPicker } from './PlacementPicker';
import { PropertySchemaModal } from './PropertySchemaModal';
import { PropertyValueCell } from './PropertyValueCell';
import { RevisionHistoryModal } from './RevisionHistoryModal';
import { SaveAsTemplateModal } from './SaveAsTemplateModal';
import { WhiteboardEditorModal } from './WhiteboardEditorModal';
import type { NavTarget } from './types';
import { NavHistoryButtons, type NavHistoryButtonsProps } from './ui/NavHistoryButtons';
import {
  downloadBlobFile,
  extractInlineHashtags,
  getNoteDisplayTitle,
  getOptionBadgeClass,
} from './ui/utils';

const SAVE_DEBOUNCE_MS = 400;
const SCROLL_HEADING_CONSUME_MS = 1800;

interface NoteCanvasProps {
  noteId: string;
  workspace: WorkspaceData;
  sidebarCollapsed: boolean;
  focusMode: boolean;
  widePage: boolean;
  quickNoteMode?: boolean;
  historyControls?: NavHistoryButtonsProps;
  scrollToHeading?: string | null;
  onConsumeScrollToHeading?: () => void;
  onToggleWidePage: () => void;
  onToggleFocusMode: () => void;
  onExitFocusMode: () => void;
  onExpandSidebar: () => void;
  onNavigate: (target: NavTarget) => void;
  onOpenNote: (noteId: string, opts?: { heading?: string | null }) => void;
  onOpenWhiteboard?: (whiteboardId: string) => void;
  onBack: () => void;
  onNewQuickNote?: () => void;
  onQuickNoteDone?: () => void;
}

export function NoteCanvas({
  noteId,
  workspace,
  sidebarCollapsed,
  focusMode,
  widePage,
  quickNoteMode = false,
  historyControls,
  scrollToHeading = null,
  onConsumeScrollToHeading,
  onToggleWidePage,
  onToggleFocusMode,
  onExitFocusMode,
  onExpandSidebar,
  onNavigate,
  onOpenNote,
  onOpenWhiteboard,
  onBack,
  onNewQuickNote,
  onQuickNoteDone,
}: NoteCanvasProps) {
  const { api, desktopSettings, isDesktop, refreshWorkspace, markLocalNoteWrite, pushToast } =
    useMote();
  const workspaceBacklinkCount = workspace.ready
    ? (workspace.backlinkCounts.get(noteId) ?? 0)
    : undefined;
  const { detail, setDetail, applyExternalDetail, backlinks, loading, externalVersion } =
    useNoteDetail(noteId, workspaceBacklinkCount);
  const { onUploadBlob, resolveBlobUrl } = useBlobHelpers();

  const summary = useMemo(
    () => workspace.notes.find((n) => n.id === noteId),
    [workspace.notes, noteId],
  );
  const note = detail ?? summary;

  const [titleDraft, setTitleDraft] = useState(note?.title ?? '');
  const titleEditingRef = useRef(false);

  // Debounced PATCH accumulator (400ms)
  const pendingPatchRef = useRef<PatchNoteInput | null>(null);
  const pendingNoteIdRef = useRef<string | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const activeNoteIdRef = useRef(noteId);
  activeNoteIdRef.current = noteId;
  const latestChangeRef = useRef<EditorContentChange | null>(null);

  // Sync external title changes when user isn't typing in title input (always reset on note switch)
  const lastTitleNoteIdRef = useRef(noteId);
  useEffect(() => {
    if (lastTitleNoteIdRef.current !== noteId) {
      lastTitleNoteIdRef.current = noteId;
      titleEditingRef.current = false;
      setTitleDraft(note?.title ?? '');
      return;
    }
    if (!titleEditingRef.current) {
      setTitleDraft(note?.title ?? '');
    }
  }, [note?.title, noteId]);

  const flushSave = useCallback(async () => {
    if (saveTimerRef.current !== null) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
    const patch = pendingPatchRef.current;
    if (!patch) return;
    const targetId = pendingNoteIdRef.current ?? activeNoteIdRef.current;
    pendingPatchRef.current = null;
    pendingNoteIdRef.current = null;

    markLocalNoteWrite(targetId);
    try {
      const updated = await api.patchNote(targetId, patch);
      if (activeNoteIdRef.current === targetId) {
        setDetail(updated);
      }
      void refreshWorkspace();
    } catch {
      // Restore patch on transient failure so next edit retries
      if (pendingNoteIdRef.current === null || pendingNoteIdRef.current === targetId) {
        pendingNoteIdRef.current = targetId;
        pendingPatchRef.current = { ...patch, ...(pendingPatchRef.current ?? {}) };
      }
    }
  }, [api, markLocalNoteWrite, refreshWorkspace, setDetail]);

  const scheduleSave = useCallback(
    (patch: PatchNoteInput, targetId: string = activeNoteIdRef.current) => {
      pendingNoteIdRef.current = targetId;
      pendingPatchRef.current = { ...(pendingPatchRef.current ?? {}), ...patch };
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
      }
      saveTimerRef.current = setTimeout(() => {
        void flushSave();
      }, SAVE_DEBOUNCE_MS);
    },
    [flushSave],
  );

  // Flush on note switch, unmount, and window unload
  useEffect(() => {
    const onBeforeUnload = () => {
      void flushSave();
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('beforeunload', onBeforeUnload);
      void flushSave();
    };
  }, [noteId, flushSave]);

  // Auto-fade topbar gently after 1.5s of continuous typing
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

  // Focus mode hover exit pill with 400ms hide grace period (quiet.md FOCUS_MODE.md)
  const [focusPillVisible, setFocusPillVisible] = useState(false);
  const focusHideTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const showFocusPill = () => {
    if (focusHideTimerRef.current) {
      clearTimeout(focusHideTimerRef.current);
      focusHideTimerRef.current = null;
    }
    setFocusPillVisible(true);
  };

  const hideFocusPillDelayed = () => {
    if (focusHideTimerRef.current) clearTimeout(focusHideTimerRef.current);
    focusHideTimerRef.current = setTimeout(() => {
      setFocusPillVisible(false);
    }, 400);
  };

  useEffect(() => {
    if (!focusMode) setFocusPillVisible(false);
    return () => {
      if (focusHideTimerRef.current) clearTimeout(focusHideTimerRef.current);
    };
  }, [focusMode]);

  // Menus & popovers
  const [moreMenuOpen, setMoreMenuOpen] = useState(false);
  const moreMenuRef = useRef<HTMLDivElement>(null);
  const [propsExpanded, setPropsExpanded] = useState(false);
  const [placementOpen, setPlacementOpen] = useState(false);
  const [globalSchemaOpen, setGlobalSchemaOpen] = useState(false);
  const [saveAsTemplateOpen, setSaveAsTemplateOpen] = useState(false);
  const [historyModalOpen, setHistoryModalOpen] = useState(false);
  const [embeddedWbModal, setEmbeddedWbModal] = useState<{
    whiteboardId: string;
    title?: string;
    onTitleChange?: (nextTitle: string) => void;
  } | null>(null);
  const [localWbPreviews, setLocalWbPreviews] = useState<Map<string, EmbeddedWhiteboardPreview>>(
    () => new Map(),
  );
  const [tagInputOpen, setTagInputOpen] = useState(false);
  const [tagDraft, setTagDraft] = useState('');
  const [addPropMenuOpen, setAddPropMenuOpen] = useState(false);
  const [explicitPropIds, setExplicitPropIds] = useState<Set<string>>(() => new Set());
  const [backlinksExpanded, setBacklinksExpanded] = useState(true);
  const editorContainerRef = useRef<HTMLDivElement>(null);
  const backlinksSectionRef = useRef<HTMLElement | null>(null);
  const openingLinkRef = useRef(false);

  useEffect(() => {
    setMoreMenuOpen(false);
    setPropsExpanded(false);
    setSaveAsTemplateOpen(false);
    setHistoryModalOpen(false);
    setEmbeddedWbModal(null);
    setExplicitPropIds(new Set());
    setTagInputOpen(false);
    setBacklinksExpanded(true);
    latestChangeRef.current = null;
    wakeTopbar();
  }, [noteId, wakeTopbar]);

  const hasDetail = Boolean(detail);
  useEffect(() => {
    if (loading || !hasDetail || !scrollToHeading || !onConsumeScrollToHeading) return;
    const timer = setTimeout(() => {
      onConsumeScrollToHeading();
    }, SCROLL_HEADING_CONSUME_MS);
    return () => clearTimeout(timer);
  }, [loading, hasDetail, noteId, scrollToHeading, onConsumeScrollToHeading]);

  useEffect(() => {
    if (!moreMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (moreMenuRef.current && !moreMenuRef.current.contains(e.target as Node)) {
        setMoreMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [moreMenuOpen]);

  const isDatabaseNote = note?.database_id === SYS_DEFAULT_DATABASE_ID;
  const isDeleted = note ? note.deleted_at !== null : false;
  const noteTags = workspace.noteTagsMap.get(noteId) ?? [];
  const noteValMap = workspace.notePropValuesMap.get(noteId);

  const currentFolderId = useMemo(
    () => (note && note.database_id === null ? workspace.folderTree.resolveNoteFolder(note) : null),
    [note, workspace.folderTree],
  );

  const linkableNotes = useMemo<LinkableNoteItem[]>(() => {
    return workspace.liveNotes
      .filter((n) => n.id !== noteId)
      .map((n) => {
        const effFolderId = workspace.folderTree.resolveNoteFolder(n);
        const folderPath =
          n.database_id === SYS_DEFAULT_DATABASE_ID
            ? (workspace.defaultDatabase?.name ?? '数据表')
            : effFolderId
              ? (workspace.folderPathById.get(effFolderId) ?? '')
              : '';
        return {
          id: n.id,
          title: getNoteDisplayTitle(n),
          excerpt: n.excerpt,
          folderId: effFolderId,
          folderPath,
          updatedAt: n.updated_at,
        };
      });
  }, [
    workspace.liveNotes,
    workspace.folderTree,
    workspace.folderPathById,
    workspace.defaultDatabase,
    noteId,
  ]);

  const handleCreateAndLinkNote = useCallback(
    async (rawTitle: string): Promise<{ id: string; title: string } | null> => {
      const cleanTitle = rawTitle.trim();
      if (!cleanTitle) return null;
      try {
        const created = await api.createNote({
          title: cleanTitle,
          folder_id: currentFolderId,
        });
        await refreshWorkspace();
        return { id: created.id, title: created.title.trim() || cleanTitle };
      } catch (err) {
        pushToast({
          tone: 'error',
          title: '创建链接文档失败',
          description: err instanceof Error ? err.message : undefined,
        });
        return null;
      }
    },
    [api, currentFolderId, refreshWorkspace, pushToast],
  );

  const findActiveNoteByLabel = useCallback(
    (rawLabel: string): LinkableNoteItem | null => {
      const trimmed = rawLabel.trim();
      if (!trimmed) return null;

      const lower = trimmed.toLowerCase();
      const directMatches = linkableNotes.filter(
        (item) => item.title.trim().toLowerCase() === lower,
      );
      if (directMatches.length > 0) {
        directMatches.sort((a, b) => {
          const aSame = (a.folderId ?? null) === (currentFolderId ?? null);
          const bSame = (b.folderId ?? null) === (currentFolderId ?? null);
          if (aSame !== bSame) return aSame ? -1 : 1;
          if (b.updatedAt !== a.updatedAt) return b.updatedAt - a.updatedAt;
          return a.id.localeCompare(b.id);
        });
        return directMatches[0]!;
      }

      if (trimmed.includes('/')) {
        const parsed = parseWikiLinkRaw(trimmed);
        if (parsed) {
          return resolveLinkableNote(parsed, linkableNotes, currentFolderId);
        }
      }

      return null;
    },
    [linkableNotes, currentFolderId],
  );

  const handleOpenNoteLink = useCallback(
    async (target: NoteLinkTarget) => {
      if (openingLinkRef.current) return;
      openingLinkRef.current = true;
      try {
        await flushSave();
        const heading = target.heading?.trim() || null;

        if (target.targetId) {
          const liveTarget = workspace.liveNotes.find((n) => n.id === target.targetId);
          if (liveTarget) {
            onOpenNote(liveTarget.id, { heading });
            return;
          }
        }

        const cleanLabel = target.label.trim();
        if (!cleanLabel) return;

        const matched = findActiveNoteByLabel(cleanLabel);
        if (matched) {
          onOpenNote(matched.id, { heading });
          return;
        }

        const created = await api.createNote({
          title: cleanLabel,
          folder_id: currentFolderId,
        });
        await refreshWorkspace();
        onOpenNote(created.id, { heading: null });
        pushToast({ tone: 'success', title: `已创建并打开《${cleanLabel}》` });
      } catch (err) {
        pushToast({
          tone: 'error',
          title: '打开双链文档失败',
          description: err instanceof Error ? err.message : undefined,
        });
      } finally {
        openingLinkRef.current = false;
      }
    },
    [
      flushSave,
      workspace.liveNotes,
      onOpenNote,
      findActiveNoteByLabel,
      api,
      currentFolderId,
      refreshWorkspace,
      pushToast,
    ],
  );

  const handleOpenBacklink = useCallback(
    async (item: BacklinkItem) => {
      await flushSave();
      onOpenNote(item.note_id, { heading: null });
    },
    [flushSave, onOpenNote],
  );

  const referencedWhiteboards = useMemo(
    () =>
      workspace.standaloneWhiteboards.filter(
        (wb) => !wb.is_embedded && wb.attached_note_ids?.includes(noteId),
      ),
    [workspace.standaloneWhiteboards, noteId],
  );

  const handleOpenReferencedWhiteboard = useCallback(
    async (targetWhiteboardId: string) => {
      await flushSave();
      onOpenWhiteboard?.(targetWhiteboardId);
    },
    [flushSave, onOpenWhiteboard],
  );

  const handleScrollToBacklinks = useCallback(() => {
    setBacklinksExpanded(true);
    requestAnimationFrame(() => {
      const target = backlinksSectionRef.current;
      if (target && typeof target.scrollIntoView === 'function') {
        target.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }
    });
  }, []);

  const editorTemplates = useMemo<EditorTemplateSummary[]>(() => {
    const list = isDatabaseNote ? workspace.databaseTemplates : workspace.noteTemplates;
    return list.map((tpl) => ({
      id: tpl.id,
      name: tpl.name,
      icon: tpl.icon || undefined,
      description: tpl.description || undefined,
    }));
  }, [isDatabaseNote, workspace.databaseTemplates, workspace.noteTemplates]);

  const handleFetchNoteHeadings = useCallback(
    async (targetNoteId: string) => {
      try {
        return await api.getNoteHeadings(targetNoteId);
      } catch {
        return [];
      }
    },
    [api],
  );

  const handleFetchExternalImage = useCallback(
    async (url: string): Promise<UploadedBlobInfo | null> => {
      if (!desktopSettings.auto_localize_images) return null;
      try {
        return await api.fetchExternalImage(url);
      } catch {
        return null;
      }
    },
    [api, desktopSettings.auto_localize_images],
  );

  const handleInsertTemplate = useCallback(
    async (templateId: string): Promise<Record<string, unknown> | null> => {
      try {
        let tpl = workspace.templateById.get(templateId);
        if (!tpl || !tpl.content_json) {
          tpl = await api.getTemplate(templateId);
        }
        if (!tpl?.content_json) return null;
        return expandTemplateContentJson(tpl.content_json);
      } catch {
        return null;
      }
    },
    [api, workspace.templateById],
  );

  const whiteboardsById = useMemo(() => {
    const map = new Map<string, EmbeddedWhiteboardPreview>();
    for (const wb of workspace.liveWhiteboards) {
      map.set(wb.id, {
        id: wb.id,
        title: wb.title || '未命名白板',
        thumbnailSvg: wb.thumbnail_svg,
        elementCount: wb.element_count,
      });
    }
    for (const [id, local] of localWbPreviews.entries()) {
      map.set(id, local);
    }
    return map;
  }, [workspace.liveWhiteboards, localWbPreviews]);

  const handleCreateEmbeddedWhiteboard = useCallback(async (): Promise<{
    id: string;
    title: string;
  } | null> => {
    try {
      const created = await api.createWhiteboard({
        title: '未命名白板',
        is_embedded: true,
      });
      setLocalWbPreviews((prev) => {
        const next = new Map(prev);
        next.set(created.id, {
          id: created.id,
          title: created.title || '未命名白板',
          thumbnailSvg: created.thumbnail_svg,
          elementCount: created.element_count,
        });
        return next;
      });
      void refreshWorkspace();
      return { id: created.id, title: created.title || '未命名白板' };
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '创建内嵌白板失败',
        description: err instanceof Error ? err.message : undefined,
      });
      return null;
    }
  }, [api, refreshWorkspace, pushToast]);

  const handleOpenWhiteboardModal = useCallback(
    (
      whiteboardId: string,
      opts?: { title?: string; onTitleChange?: (nextTitle: string) => void },
    ) => {
      setEmbeddedWbModal({
        whiteboardId,
        title: opts?.title,
        onTitleChange: opts?.onTitleChange,
      });
    },
    [],
  );

  const handleExportWhiteboardSvg = useCallback(
    async (whiteboardId: string, title?: string) => {
      try {
        const wb = await api.getWhiteboard(whiteboardId);
        const scene = normalizeScene(wb.scene_json);
        const theme =
          typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
            ? 'dark'
            : 'light';
        exportSceneAsSvgFile(scene, title || wb.title || '未命名白板', { theme });
        pushToast({ tone: 'success', title: '已导出白板 SVG' });
      } catch {
        pushToast({ tone: 'error', title: '导出白板 SVG 失败' });
      }
    },
    [api, pushToast],
  );

  const handleEmbeddedWbSaved = useCallback(
    (updated: { id: string; title: string; thumbnail_svg: string; element_count: number }) => {
      setLocalWbPreviews((prev) => {
        const next = new Map(prev);
        next.set(updated.id, {
          id: updated.id,
          title: updated.title || '未命名白板',
          thumbnailSvg: updated.thumbnail_svg,
          elementCount: updated.element_count,
        });
        return next;
      });
    },
    [],
  );

  const handleEmbeddedWbOpenNote = useCallback(
    (targetId: string) => {
      void flushSave().then(() => onOpenNote(targetId, { heading: null }));
    },
    [flushSave, onOpenNote],
  );

  const handleCloseEmbeddedWb = useCallback(() => {
    setEmbeddedWbModal(null);
  }, []);

  const handleRevisionRestored = useCallback(
    (restored: NoteDetail) => {
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
        saveTimerRef.current = null;
      }
      pendingPatchRef.current = null;
      pendingNoteIdRef.current = null;
      titleEditingRef.current = false;
      latestChangeRef.current = null;
      setTitleDraft(restored.title);
      applyExternalDetail(restored);
    },
    [applyExternalDetail],
  );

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
      const hasVal =
        valRec &&
        valRec.deleted_at === null &&
        (() => {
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
    !quickNoteMode &&
    (isDatabaseNote || noteTags.length > 0 || visibleProps.length > 0 || tagInputOpen);

  // Breadcrumb segments
  const breadcrumbs = useMemo(() => {
    if (!note) return [{ label: '我的文档', target: { kind: 'home' } as NavTarget }];
    if (note.database_id === SYS_DEFAULT_DATABASE_ID) {
      return [
        {
          label: workspace.defaultDatabase?.name ?? '数据表',
          target: { kind: 'database' } as NavTarget,
        },
      ];
    }
    const items: Array<{ label: string; target: NavTarget }> = [
      { label: '我的文档', target: { kind: 'home' } },
    ];
    const effFolderId = workspace.folderTree.resolveNoteFolder(note);
    if (effFolderId) {
      const ancs = workspace.folderTree.ancestorIds(effFolderId);
      for (const ancId of ancs) {
        const f = workspace.folderById.get(ancId);
        if (f) items.push({ label: f.name, target: { kind: 'folder', folderId: f.id } });
      }
      const cur = workspace.folderById.get(effFolderId);
      if (cur) items.push({ label: cur.name, target: { kind: 'folder', folderId: cur.id } });
    }
    return items;
  }, [note, workspace.defaultDatabase, workspace.folderTree, workspace.folderById]);

  const handleTitleChange = (nextTitle: string) => {
    titleEditingRef.current = true;
    setTitleDraft(nextTitle);
    markTypingActivity();
    scheduleSave({ title: nextTitle }, noteId);
  };

  const handleTitleBlur = () => {
    titleEditingRef.current = false;
    if (pendingPatchRef.current?.title !== undefined) {
      void flushSave();
    }
  };

  const handleContentChange = useCallback(
    (change: EditorContentChange) => {
      latestChangeRef.current = change;
      markTypingActivity();
      scheduleSave(
        {
          content_json: change.content_json,
          plain_text: change.plain_text,
          excerpt: change.excerpt,
          cover_blob_hash: change.cover_blob_hash,
        },
        noteId,
      );
    },
    [noteId, markTypingActivity, scheduleSave],
  );

  const handleSyncInlineHashtags = async () => {
    const text = latestChangeRef.current?.plain_text ?? detail?.plain_text ?? '';
    const inlineTags = extractInlineHashtags(text);
    if (inlineTags.length === 0) return;
    const existing = new Set(noteTags.map((t) => t.label.toLowerCase()));
    const toAdd = inlineTags.filter((t) => !existing.has(t.toLowerCase()));
    if (toAdd.length === 0) return;
    const merged = [...noteTags.map((t) => t.label), ...toAdd];
    markLocalNoteWrite(noteId);
    await api.patchNote(noteId, { tags: merged });
    await refreshWorkspace();
  };

  const handleAddTag = async (raw: string) => {
    const cleaned = raw.replace(/^#/, '').trim();
    setTagDraft('');
    if (!cleaned) return;
    const existingLabels = noteTags.map((t) => t.label);
    if (existingLabels.some((l) => l.toLowerCase() === cleaned.toLowerCase())) return;
    markLocalNoteWrite(noteId);
    await api.patchNote(noteId, { tags: [...existingLabels, cleaned] });
    await refreshWorkspace();
  };

  const handleRemoveTag = async (labelToRemove: string) => {
    const nextLabels = noteTags
      .map((t) => t.label)
      .filter((l) => l.toLowerCase() !== labelToRemove.toLowerCase());
    markLocalNoteWrite(noteId);
    await api.patchNote(noteId, { tags: nextLabels });
    await refreshWorkspace();
  };

  const handleTogglePin = async () => {
    if (!note) return;
    markLocalNoteWrite(noteId);
    const updated = await api.patchNote(noteId, { pinned: !note.pinned });
    setDetail(updated);
    await refreshWorkspace();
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
            await api.enableDatabase();
          }
          markLocalNoteWrite(noteId);
          await api.patchNote(noteId, {
            folder_id: null,
            database_id: SYS_DEFAULT_DATABASE_ID,
            set_placement: true,
          });
          await refreshWorkspace();
          pushToast({ tone: 'success', title: '已移入数据表' });
        })();
      } else if (cmd === 'prop' || cmd === 'property') {
        setPropsExpanded(true);
        setGlobalSchemaOpen(true);
      }
    },
    [noteId, api, workspace.defaultDatabase, markLocalNoteWrite, refreshWorkspace, pushToast],
  );

  const handleExportMarkdown = async () => {
    await flushSave();
    const safeName = `${getNoteDisplayTitle(note ?? {}).replace(/[\\/:*?"<>|]/g, '_')}.md`;
    try {
      const url = api.exportNoteMarkdownUrl(noteId);
      const res = await fetch(url);
      if (res.ok) {
        const text = await res.text();
        downloadBlobFile(safeName, text, 'text/markdown;charset=utf-8');
        pushToast({ tone: 'success', title: `已导出 ${safeName}` });
        return;
      }
    } catch {
      // Fallback to client-side Markdown serialization
    }
    const contentDoc = latestChangeRef.current?.content_json ?? detail?.content_json;
    const bodyMd = contentDoc ? docToMarkdown(contentDoc) : detail?.plain_text ?? '';
    const md = titleDraft.trim() ? `# ${titleDraft.trim()}\n\n${bodyMd}\n` : `${bodyMd}\n`;
    downloadBlobFile(safeName, md, 'text/markdown;charset=utf-8');
    pushToast({ tone: 'success', title: `已导出 ${safeName}` });
  };

  if (!note && !loading) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-sm text-[var(--text-muted)]">
        <p>该文档不存在或已被移除</p>
        <button
          type="button"
          onClick={onBack}
          className="rounded-[10px] bg-[var(--bg-subtle)] px-3.5 py-1.5 text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
        >
          返回我的文档
        </button>
      </div>
    );
  }

  const isBlankFreshNote = Boolean(
    detail && !detail.title.trim() && !detail.plain_text.trim() && !isDeleted,
  );

  const backlinksPill =
    !quickNoteMode && (backlinks.length > 0 || referencedWhiteboards.length > 0) ? (
      <div className="inline-flex items-center gap-1.5">
        {backlinks.length > 0 && (
          <button
            type="button"
            data-testid="note-backlinks-pill"
            onClick={handleScrollToBacklinks}
            title="查看文末反向链接"
            className="inline-flex items-center gap-1 rounded-full bg-[var(--bg-subtle)] px-2 py-0.5 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <Link2 className="h-3 w-3 opacity-70" strokeWidth={1.7} aria-hidden="true" />
            <span>{backlinks.length} 篇反链</span>
          </button>
        )}
        {referencedWhiteboards.length > 0 && (
          <button
            type="button"
            data-testid="note-whiteboards-pill"
            onClick={handleScrollToBacklinks}
            title="查看所在白板"
            className="inline-flex items-center gap-1 rounded-full bg-[var(--bg-subtle)] px-2 py-0.5 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <PenTool className="h-3 w-3 opacity-70" strokeWidth={1.7} aria-hidden="true" />
            <span>{referencedWhiteboards.length} 块白板</span>
          </button>
        )}
      </div>
    ) : null;

  return (
    <div
      className="relative flex h-full flex-col"
      data-testid="note-canvas"
      data-focus-mode={focusMode ? 'true' : 'false'}
      data-quicknote-mode={quickNoteMode ? 'true' : 'false'}
      onMouseMove={() => zenFaded && wakeTopbar()}
    >
      {/* True Focus Mode top hover sensor & exit pill */}
      {focusMode && (
        <div
          onMouseEnter={showFocusPill}
          onMouseLeave={hideFocusPillDelayed}
          className="fixed inset-x-0 top-0 z-40 flex h-12 items-center justify-center"
        >
          <button
            type="button"
            data-testid="exit-focus-pill"
            onClick={onExitFocusMode}
            className={`mote-popover inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs text-[var(--text-secondary)] transition-opacity duration-300 hover:text-[var(--text-primary)] ${
              focusPillVisible ? 'opacity-100' : 'pointer-events-none opacity-0'
            }`}
          >
            <Minimize2 className="h-3.5 w-3.5" />
            <span>退出专注模式</span>
            <kbd className="ml-1 font-mono text-[10px] text-[var(--text-muted)]">Esc</kbd>
          </button>
        </div>
      )}

      {/* Quick Note Minimal Topbar (/?quicknote=1) — ultra-faint 新建 / 完成 only */}
      {quickNoteMode && !focusMode && (
        <header
          data-testid="quicknote-topbar"
          className={`flex shrink-0 items-center justify-end gap-1.5 px-5 ${
            isDesktop ? 'mote-drag-region h-11 pt-2' : 'h-11'
          }`}
        >
          <button
            type="button"
            data-testid="quicknote-new-btn"
            onClick={async () => {
              await flushSave();
              await handleSyncInlineHashtags();
              onNewQuickNote?.();
            }}
            className="mote-no-drag rounded-[8px] px-2.5 py-1 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            新建
          </button>
          <button
            type="button"
            data-testid="quicknote-done-btn"
            onClick={async () => {
              await flushSave();
              await handleSyncInlineHashtags();
              onQuickNoteDone?.();
            }}
            className="mote-no-drag rounded-[8px] px-2.5 py-1 text-xs font-medium text-[var(--text-secondary)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            完成
          </button>
        </header>
      )}

      {/* Standard Quiet Topbar — ZERO border-b, minimal breadcrumb + ☆ + single … menu */}
      {!focusMode && !quickNoteMode && (
        <header
          data-testid="note-canvas-topbar"
          onMouseEnter={wakeTopbar}
          onFocus={wakeTopbar}
          className={`flex shrink-0 items-center justify-between gap-2 px-5 transition-opacity duration-500 ${
            isDesktop ? 'mote-drag-region h-12 pt-2' : 'h-12'
          } ${zenFaded ? 'opacity-20 hover:opacity-100 focus-within:opacity-100' : 'opacity-100'}`}
        >
          <div className="mote-no-drag flex min-w-0 items-center gap-1 text-xs text-[var(--text-muted)]">
            {sidebarCollapsed && (
              <button
                type="button"
                onClick={onExpandSidebar}
                title="展开侧栏 (⌘\)"
                aria-label="展开侧栏"
                className="mr-0.5 flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--icon-primary)] opacity-70 hover:bg-[var(--bg-hover)] hover:opacity-100"
              >
                <PanelLeftOpen className="h-4 w-4" />
              </button>
            )}
            {historyControls && <NavHistoryButtons {...historyControls} />}
            <nav aria-label="文档路径" className="flex min-w-0 items-center gap-0.5">
              {breadcrumbs.map((crumb, idx) => (
                <span key={`${crumb.label}-${idx}`} className="inline-flex min-w-0 items-center gap-0.5">
                  {idx > 0 && <ChevronRight className="h-3 w-3 shrink-0 opacity-60" />}
                  <button
                    type="button"
                    data-testid={idx === 0 ? 'canvas-back-btn' : undefined}
                    onClick={async () => {
                      await flushSave();
                      await handleSyncInlineHashtags();
                      onNavigate(crumb.target);
                    }}
                    className="max-w-[140px] truncate rounded-[6px] px-1.5 py-1 transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                  >
                    {crumb.label}
                  </button>
                </span>
              ))}
            </nav>
          </div>

          {!isDeleted && note && (
            <div className="mote-no-drag flex shrink-0 items-center gap-0.5">
              {/* ☆ Pin toggle */}
              <button
                type="button"
                onClick={() => void handleTogglePin()}
                title={note.pinned ? '取消置顶' : '置顶文档'}
                aria-label={note.pinned ? '取消置顶' : '置顶'}
                data-testid="canvas-pin-btn"
                className={`flex h-7 w-7 items-center justify-center rounded-[8px] transition-colors hover:bg-[var(--bg-hover)] ${
                  note.pinned
                    ? 'text-[var(--accent)]'
                    : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
                }`}
              >
                <Star className={`h-4 w-4 ${note.pinned ? 'fill-current' : ''}`} strokeWidth={1.7} />
              </button>

              {/* Single … overflow menu */}
              <div ref={moreMenuRef} className="relative">
                <button
                  type="button"
                  onClick={() => setMoreMenuOpen((v) => !v)}
                  title="更多操作"
                  aria-label="更多操作"
                  data-testid="canvas-more-btn"
                  className="flex h-7 w-7 items-center justify-center rounded-[8px] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                >
                  <MoreHorizontal className="h-4 w-4" />
                </button>

                {moreMenuOpen && (
                  <div
                    role="menu"
                    className="mote-popover absolute right-0 top-full z-50 mt-1.5 w-48 rounded-[10px] p-1 text-xs"
                  >
                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        onToggleFocusMode();
                      }}
                      className="flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <span className="flex items-center gap-2">
                        <Maximize2 className="h-3.5 w-3.5 opacity-65" />
                        专注模式
                      </span>
                      <span className="font-mono text-[10px] text-[var(--text-muted)]">⌘.</span>
                    </button>

                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        onToggleWidePage();
                      }}
                      className="flex w-full items-center justify-between rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <span className="flex items-center gap-2">
                        <MoveHorizontal className="h-3.5 w-3.5 opacity-65" />
                        宽页显示
                      </span>
                      {widePage && <Check className="h-3.5 w-3.5 text-[var(--accent)]" />}
                    </button>

                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        setPropsExpanded((v) => !v);
                        if (!hasAnyMetadata) setTagInputOpen(true);
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <SlidersHorizontal className="h-3.5 w-3.5 opacity-65" />
                      {propsExpanded ? '收起标签与属性' : '标签与属性'}
                    </button>

                    <button
                      type="button"
                      role="menuitem"
                      data-testid="canvas-move-btn"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        setPlacementOpen(true);
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <FolderInput className="h-3.5 w-3.5 opacity-65" />
                      移入目录 / 数据表
                    </button>

                    <button
                      type="button"
                      role="menuitem"
                      data-testid="canvas-revision-history-btn"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        void flushSave();
                        setHistoryModalOpen(true);
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <History className="h-3.5 w-3.5 opacity-65" />
                      版本历史
                    </button>

                    <button
                      type="button"
                      role="menuitem"
                      data-testid="canvas-save-as-template-btn"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        void flushSave();
                        setSaveAsTemplateOpen(true);
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <LayoutTemplate className="h-3.5 w-3.5 opacity-65" />
                      存为模板
                    </button>

                    <button
                      type="button"
                      role="menuitem"
                      onClick={() => {
                        setMoreMenuOpen(false);
                        void handleExportMarkdown();
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      <Download className="h-3.5 w-3.5 opacity-65" />
                      导出 Markdown
                    </button>

                    <div className="my-1 border-t border-[var(--border-faint)]" />

                    <button
                      type="button"
                      role="menuitem"
                      onClick={async () => {
                        setMoreMenuOpen(false);
                        await flushSave();
                        await api.deleteNote(noteId);
                        await refreshWorkspace();
                        onBack();
                        pushToast({
                          tone: 'info',
                          title: '文档已移至回收站',
                          actionLabel: '撤销',
                          onAction: () => void api.restoreNote(noteId).then(() => refreshWorkspace()),
                        });
                      }}
                      className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-[var(--danger)] hover:bg-[var(--danger-soft)]"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      移至回收站
                    </button>
                  </div>
                )}
              </div>
            </div>
          )}
        </header>
      )}

      {/* Trash Read-Only Notice */}
      {isDeleted && (
        <div className="mx-6 mb-2 flex items-center justify-between rounded-[12px] bg-[var(--bg-subtle)] px-4 py-2 text-xs text-[var(--text-secondary)]">
          <span>该文档位于回收站中（只读预览）</span>
          <button
            type="button"
            onClick={async () => {
              await api.restoreNote(noteId);
              await refreshWorkspace();
              pushToast({ tone: 'success', title: '已从回收站还原文档' });
            }}
            className="inline-flex items-center gap-1 rounded-[8px] bg-[var(--text-primary)] px-2.5 py-1 text-xs font-medium text-[var(--bg-paper)] hover:opacity-90"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            还原文档
          </button>
        </div>
      )}

      {/* Centered Pure Paper Canvas (820px default / 1120px wide) */}
      <div
        className={`flex-1 overflow-y-auto px-6 pb-32 mote-scroll md:px-12 ${
          focusMode ? 'pt-16' : quickNoteMode ? 'pt-3' : 'pt-8 md:pt-12'
        }`}
      >
        <div
          className="mx-auto w-full transition-[max-width] duration-200"
          style={{ maxWidth: quickNoteMode ? '640px' : widePage ? '1120px' : '820px' }}
        >
          {/* Quiet.md 34px / 1.55 Document Title + Zero-Footprint Metadata */}
          <div className="group/header mb-5">
            <input
              type="text"
              value={titleDraft}
              readOnly={isDeleted}
              onChange={(e) => handleTitleChange(e.target.value)}
              onBlur={handleTitleBlur}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  const pm = editorContainerRef.current?.querySelector<HTMLElement>('.mote-prosemirror');
                  pm?.focus();
                }
              }}
              placeholder={quickNoteMode ? '标题（可选）' : '无标题'}
              aria-label="笔记标题"
              data-testid="canvas-title-input"
              style={{ fontWeight: 'var(--doc-title-weight, 500)' }}
              className="w-full bg-transparent text-[34px] leading-[1.55] tracking-[-0.02em] text-[var(--text-primary)] placeholder:text-[var(--text-faint)] outline-none"
            />

            {/* Progressive Property Strip — ZERO footprint when normal note has no metadata & 0 backlinks */}
            {!quickNoteMode &&
              (!hasAnyMetadata ? (
                backlinksPill ? (
                  <div className="mt-1.5 flex flex-wrap items-center gap-2">
                    {backlinksPill}
                    {!isDeleted && (
                      <div className="flex items-center gap-3 text-xs text-[var(--text-muted)] opacity-0 transition-opacity group-hover/header:opacity-100 focus-within:opacity-100">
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
                      </div>
                    )}
                  </div>
                ) : (
                  !isDeleted && (
                    <div className="mt-0.5 flex h-5 items-center gap-3 text-xs text-[var(--text-muted)] opacity-0 transition-opacity group-hover/header:opacity-100 focus-within:opacity-100">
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
                    </div>
                  )
                )
              ) : !propsExpanded ? (
                /* Collapsed ultra-faint 1-row capsule strip */
                <div className="mt-2 flex flex-wrap items-center gap-1.5">
                  {noteTags.map((tag) => (
                    <span
                      key={tag.id}
                      className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs ${getOptionBadgeClass(tag.color)}`}
                    >
                      #{tag.label}
                      {!isDeleted && (
                        <button
                          type="button"
                          onClick={() => void handleRemoveTag(tag.label)}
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
                    className="inline-flex items-center gap-0.5 rounded-[6px] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                  >
                    <ChevronRight className="h-3 w-3" />
                    展开
                  </button>

                  {backlinksPill}
                </div>
              ) : (
                /* Expanded frameless property key-value list */
                <div className="mt-3 space-y-1.5 border-y border-[var(--border-faint)] py-3 text-xs">
                  <div className="flex items-center justify-between pb-1">
                    <span className="text-[11px] font-medium text-[var(--text-muted)]">属性</span>
                    <div className="flex items-center gap-2">
                      {backlinksPill}
                      <button
                        type="button"
                        onClick={() => setPropsExpanded(false)}
                        className="inline-flex items-center gap-0.5 rounded-[6px] px-1.5 py-0.5 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                      >
                        <ChevronDown className="h-3 w-3" />
                        收起
                      </button>
                    </div>
                  </div>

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
                            className="inline-flex items-center gap-1 rounded-[8px] px-2 py-1 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                          >
                            <Plus className="h-3 w-3" />
                            添加已有属性
                          </button>
                          {addPropMenuOpen && (
                            <div className="mote-popover absolute left-0 top-full z-40 mt-1 w-44 rounded-[10px] p-1">
                              {unattachedGlobalProps.map((p) => (
                                <button
                                  key={p.id}
                                  type="button"
                                  onClick={() => {
                                    setExplicitPropIds((prev) => new Set(prev).add(p.id));
                                    setAddPropMenuOpen(false);
                                  }}
                                  className="flex w-full items-center rounded-[8px] px-2.5 py-1.5 text-left text-xs text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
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
                        className="inline-flex items-center gap-1 rounded-[8px] px-2 py-1 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
                      >
                        <Plus className="h-3 w-3" />
                        新建全局属性
                      </button>
                    </div>
                  )}
                </div>
              ))}
          </div>

          {/* Native Tiptap ProseMirror JSON Rich Block Editor */}
          <div ref={editorContainerRef} className="mote-editor-shell min-h-[55vh]">
            {!loading && detail ? (
              <NoteEditor
                key={noteId}
                noteId={noteId}
                initialContent={detail.content_json}
                externalContent={detail.content_json}
                externalVersion={externalVersion}
                onContentChange={handleContentChange}
                onUploadBlob={onUploadBlob}
                resolveBlobUrl={resolveBlobUrl}
                onSlashCommand={handleSlashCommand}
                templates={editorTemplates}
                onInsertTemplate={handleInsertTemplate}
                linkableNotes={linkableNotes}
                currentFolderId={currentFolderId}
                onOpenNoteLink={(target) => void handleOpenNoteLink(target)}
                onCreateAndLinkNote={handleCreateAndLinkNote}
                fetchNoteHeadings={handleFetchNoteHeadings}
                onFetchExternalImage={
                  desktopSettings.auto_localize_images ? handleFetchExternalImage : undefined
                }
                showToc={!quickNoteMode}
                scrollToHeading={scrollToHeading}
                whiteboardsById={whiteboardsById}
                onCreateWhiteboard={handleCreateEmbeddedWhiteboard}
                onOpenWhiteboardModal={handleOpenWhiteboardModal}
                onExportWhiteboardSvg={(id, title) => void handleExportWhiteboardSvg(id, title)}
                onEscape={() => {
                  if (focusMode) onExitFocusMode();
                  else wakeTopbar();
                }}
                autoFocus={quickNoteMode || isBlankFreshNote}
                readOnly={isDeleted}
                disableMobileBar={isDesktop || quickNoteMode}
                placeholder={quickNoteMode ? '想到就写… 自动保存' : '开始写作… 输入 / 插入块'}
              />
            ) : (
              <div className="py-8 text-sm text-[var(--text-muted)]">正在打开文档…</div>
            )}
          </div>

          {!quickNoteMode && (
            <BacklinksSection
              backlinks={backlinks}
              referencedWhiteboards={referencedWhiteboards}
              expanded={backlinksExpanded}
              onToggleExpanded={() => setBacklinksExpanded((v) => !v)}
              onOpenBacklink={(item) => void handleOpenBacklink(item)}
              onOpenWhiteboard={
                onOpenWhiteboard ? (wbId) => void handleOpenReferencedWhiteboard(wbId) : undefined
              }
              sectionRef={backlinksSectionRef}
            />
          )}
        </div>
      </div>

      {placementOpen && note && (
        <PlacementPicker
          note={note}
          workspace={workspace}
          onMove={async (target) => {
            markLocalNoteWrite(noteId);
            const updated = await api.patchNote(noteId, {
              folder_id: target.folder_id,
              database_id: target.database_id,
              set_placement: true,
            });
            setDetail(updated);
            await refreshWorkspace();
            pushToast({ tone: 'info', title: '已移动文档位置' });
          }}
          onCreateFolderAndMove={async (name) => {
            const folder = await api.createFolder({ name });
            markLocalNoteWrite(noteId);
            const updated = await api.patchNote(noteId, {
              folder_id: folder.id,
              database_id: null,
              set_placement: true,
            });
            setDetail(updated);
            await refreshWorkspace();
            pushToast({ tone: 'success', title: `已移入新目录「${folder.name}」` });
          }}
          onClose={() => setPlacementOpen(false)}
        />
      )}

      {globalSchemaOpen && (
        <PropertySchemaModal
          databaseId={null}
          title="管理全局属性"
          properties={workspace.globalPropertyDefs}
          onCreated={(def) => {
            setExplicitPropIds((prev) => new Set(prev).add(def.id));
            setPropsExpanded(true);
          }}
          onClose={() => setGlobalSchemaOpen(false)}
        />
      )}

      {saveAsTemplateOpen && note && (
        <SaveAsTemplateModal
          noteId={noteId}
          defaultName={
            titleDraft.trim() ||
            (getNoteDisplayTitle(note) !== '无标题' ? getNoteDisplayTitle(note) : '')
          }
          defaultScope="any"
          tagCount={noteTags.length}
          propertyCount={visibleProps.length}
          onBeforeSave={flushSave}
          onSaved={(created) => {
            pushToast({
              tone: 'success',
              title: `已存为模板「${created.name}」`,
              actionLabel: '打开模板',
              onAction: () => onNavigate({ kind: 'templates', templateId: created.id }),
            });
          }}
          onClose={() => setSaveAsTemplateOpen(false)}
        />
      )}

      {historyModalOpen && note && (
        <RevisionHistoryModal
          open={historyModalOpen}
          noteId={noteId}
          currentTitle={titleDraft}
          currentPlainText={latestChangeRef.current?.plain_text ?? detail?.plain_text ?? ''}
          onRestored={handleRevisionRestored}
          onClose={() => setHistoryModalOpen(false)}
        />
      )}

      {embeddedWbModal && (
        <WhiteboardEditorModal
          whiteboardId={embeddedWbModal.whiteboardId}
          initialTitle={embeddedWbModal.title}
          workspace={workspace}
          readOnly={isDeleted}
          onTitleChange={embeddedWbModal.onTitleChange}
          onSaved={handleEmbeddedWbSaved}
          onOpenNote={handleEmbeddedWbOpenNote}
          onClose={handleCloseEmbeddedWb}
        />
      )}
    </div>
  );
}

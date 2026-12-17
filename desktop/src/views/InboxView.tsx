import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Archive,
  Brain,
  CheckSquare,
  ChevronLeft,
  ChevronRight,
  Clock,
  ExternalLink,
  FolderInput,
  Hash,
  ImagePlus,
  Inbox,
  ListTodo,
  MoreHorizontal,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  SlidersHorizontal,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { PillSwitch } from '../components/PillSwitch';
import { SegmentedGlassPill } from '../components/SegmentedGlassPill';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { Checkbox } from '../components/Checkbox';
import { modKey, tagColorClass } from '../utils/format';
import { formatAcceleratorDisplay } from '../utils/shortcuts';
import type { InboxItem, InboxPolicy } from '../types/mote';
import { SYS_FOLDER_INBOX_ID } from '../types/mote';
import {
  applyMarkdownEnterContinuation,
  deriveCollectionRecordTitle,
  describeInboxLifecycle,
  formatInboxCardTime,
  groupInboxItemsByTimeline,
  sortInboxItemsForHydration,
} from './inbox/inboxUtils';
import { InboxMarkdown, type InboxImageAsset } from './inbox/InboxMarkdown';
import { InboxTriageModal, type InboxTriageDestination } from './inbox/InboxTriageModal';

type InboxFilterTab = 'active' | 'stale' | 'all';

const STAGE1_PRESETS = [
  { label: '3d', value: 3 },
  { label: '7d', value: 7 },
  { label: '14d', value: 14 },
  { label: '30d', value: 30 },
];

const STAGE2_PRESETS = [
  { label: '14d', value: 14 },
  { label: '30d', value: 30 },
  { label: '60d', value: 60 },
  { label: '90d', value: 90 },
];

interface InboxCacheEntry {
  items: InboxItem[];
  activeCount: number;
  staleCount: number;
  policy: InboxPolicy | null;
}

interface PendingImage {
  sha256: string;
  name: string;
}

interface CardMenuState {
  item: InboxItem;
  x: number;
  y: number;
}

interface LightboxState {
  images: InboxImageAsset[];
  index: number;
}

// Module-level SWR cache so navigating to Inbox renders immediately on Frame 0 with zero loading stutter.
const warmInboxCache = new Map<string, InboxCacheEntry>();

function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (target.isContentEditable) return true;
  return Boolean(target.closest('.ProseMirror'));
}

export default function InboxView({ useGlobalTopbar = false }: { useGlobalTopbar?: boolean }) {
  const {
    api,
    workspace,
    desktopSettings,
    sseTick,
    commandPaletteOpen,
    shortcutsOpen,
    lintModalOpen,
    navigate,
    refreshWorkspace,
    pushToast,
    prefetchNote,
  } = useWorkspace();
  const apiBase = api.getBaseUrl();

  const [tab, setTab] = useState<InboxFilterTab>('active');
  const [tagFilter, setTagFilter] = useState<string>('');
  const cacheKey = `${apiBase}::${tab}::${tagFilter}`;

  const hydrateFromWorkspace = (): InboxCacheEntry | null => {
    const notes = (workspace?.notes || []).filter(
      (n) => !n.deleted_at && !n.effective_hidden && !n.database_id && n.folder_id === SYS_FOLDER_INBOX_ID,
    );
    let act = 0;
    let stl = 0;
    const mapped: InboxItem[] = [];
    for (const n of notes) {
      const st = n.inbox_state === 'stale' ? 'stale' : 'active';
      if (st === 'stale') stl++;
      else act++;
      if (tab !== 'all' && st !== tab) continue;
      if (tagFilter && !(n.tags || []).includes(tagFilter)) continue;
      mapped.push({
        ...n,
        inbox_state: st,
        markdown: n.excerpt || '',
        age_days: Math.max(0, Math.floor((Date.now() - (n.created_at || n.updated_at || Date.now())) / 86_400_000)),
        exempt: Boolean(n.pinned),
      });
    }
    return {
      items: sortInboxItemsForHydration(mapped),
      activeCount: act,
      staleCount: stl,
      policy: null,
    };
  };

  const initialEntry = warmInboxCache.get(cacheKey) ?? hydrateFromWorkspace();
  const [items, setItems] = useState<InboxItem[]>(() => initialEntry?.items ?? []);
  const [activeCount, setActiveCount] = useState(() => initialEntry?.activeCount ?? 0);
  const [staleCount, setStaleCount] = useState(() => initialEntry?.staleCount ?? 0);
  const [policy, setPolicy] = useState<InboxPolicy | null>(() => initialEntry?.policy ?? null);
  const [loading, setLoading] = useState(() => !initialEntry);

  // Compact-by-default Rich Capture Composer state
  const [draftTitle, setDraftTitle] = useState('');
  const [draft, setDraft] = useState('');
  const [draftTags, setDraftTags] = useState<string[]>([]);
  const [draftTagInput, setDraftTagInput] = useState('');
  const [addingTag, setAddingTag] = useState(false);
  const [draftPinned, setDraftPinned] = useState(false);
  const [draftImages, setDraftImages] = useState<PendingImage[]>([]);
  const [dragActive, setDragActive] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const [uploadingImg, setUploadingImg] = useState(false);
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  // Inline card editing state (edit both title and body directly inside Inbox)
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editTitle, setEditTitle] = useState('');
  const [editBody, setEditBody] = useState('');
  const [savingEdit, setSavingEdit] = useState(false);

  // Policy popover, unified Triage modal, card overflow menu & lightbox
  const [policyOpen, setPolicyOpen] = useState(false);
  const [sweeping, setSweeping] = useState(false);
  const [triageTargets, setTriageTargets] = useState<InboxItem[] | null>(null);
  const [cardMenu, setCardMenu] = useState<CardMenuState | null>(null);
  const [lightbox, setLightbox] = useState<LightboxState | null>(null);
  const policyRef = useRef<HTMLDivElement | null>(null);
  const cardMenuRef = useRef<HTMLDivElement | null>(null);

  // Batch Triage & Desktop Keyboard Focus state
  const [batchMode, setBatchMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [focusedId, setFocusedId] = useState<string | null>(null);
  const lastSelectedIdRef = useRef<string | null>(null);
  const cardRefs = useRef<Map<string, HTMLElement>>(new Map());

  const loadInbox = useCallback(async () => {
    try {
      const res = await api.listInbox({ state: tab, tag: tagFilter || undefined, limit: 200 });
      const nextEntry: InboxCacheEntry = {
        items: res.items || [],
        activeCount: res.active_count || 0,
        staleCount: res.stale_count || 0,
        policy: res.policy,
      };
      warmInboxCache.set(`${apiBase}::${tab}::${tagFilter}`, nextEntry);
      setItems(nextEntry.items);
      setActiveCount(nextEntry.activeCount);
      setStaleCount(nextEntry.staleCount);
      setPolicy(nextEntry.policy);
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to load Inbox: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setLoading(false);
    }
  }, [api, apiBase, pushToast, tab, tagFilter]);

  useEffect(() => {
    const cached = warmInboxCache.get(`${apiBase}::${tab}::${tagFilter}`);
    if (cached) {
      setItems(cached.items);
      setActiveCount(cached.activeCount);
      setStaleCount(cached.staleCount);
      if (cached.policy) setPolicy(cached.policy);
      setLoading(false);
    }
    void loadInbox();
  }, [apiBase, loadInbox, sseTick, tab, tagFilter]);

  // Prune stale selections & focus when items change
  useEffect(() => {
    const visibleIds = new Set(items.map((it) => it.id));
    setSelectedIds((prev) => {
      let changed = false;
      const next = new Set<string>();
      for (const id of prev) {
        if (visibleIds.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : prev;
    });
    setFocusedId((prev) => (prev && visibleIds.has(prev) ? prev : null));
  }, [items]);

  // Close policy popover / card overflow menu / lightbox on outside click or Escape
  useEffect(() => {
    if (!policyOpen && !cardMenu && !lightbox) return;
    const onDown = (e: MouseEvent) => {
      if (policyOpen && policyRef.current && !policyRef.current.contains(e.target as Node)) {
        setPolicyOpen(false);
      }
      if (cardMenu && cardMenuRef.current && !cardMenuRef.current.contains(e.target as Node)) {
        setCardMenu(null);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        if (lightbox) setLightbox(null);
        else if (cardMenu) setCardMenu(null);
        else if (policyOpen) setPolicyOpen(false);
      } else if (lightbox && lightbox.images.length > 1) {
        if (e.key === 'ArrowRight') {
          e.preventDefault();
          setLightbox((prev) =>
            prev ? { ...prev, index: (prev.index + 1) % prev.images.length } : null,
          );
        } else if (e.key === 'ArrowLeft') {
          e.preventDefault();
          setLightbox((prev) =>
            prev ? { ...prev, index: (prev.index - 1 + prev.images.length) % prev.images.length } : null,
          );
        }
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [cardMenu, lightbox, policyOpen]);

  const timelineGroups = useMemo(() => groupInboxItemsByTimeline(items), [items]);

  const orderedItems = useMemo(
    () => timelineGroups.flatMap((g) => g.items),
    [timelineGroups],
  );

  // Scroll keyboard-focused card cleanly into view
  useEffect(() => {
    if (!focusedId) return;
    const el = cardRefs.current.get(focusedId);
    el?.scrollIntoView?.({ block: 'nearest', behavior: 'smooth' });
  }, [focusedId]);

  const resizeComposer = (el: HTMLTextAreaElement | null) => {
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(260, Math.max(34, el.scrollHeight))}px`;
  };

  const handleDraftChange = (val: string) => {
    setDraft(val);
    resizeComposer(composerRef.current);
  };

  const commitTagDraft = (override?: string) => {
    const clean = (override ?? draftTagInput).replace(/^#/, '').trim();
    if (clean && !draftTags.includes(clean)) {
      setDraftTags((prev) => [...prev, clean]);
    }
    setDraftTagInput('');
    setAddingTag(false);
  };

  const insertChecklistAtCursor = () => {
    const el = composerRef.current;
    if (!el) {
      setDraft((prev) => (prev ? `${prev}\n- [ ] ` : '- [ ] '));
      return;
    }
    const start = el.selectionStart ?? draft.length;
    const end = el.selectionEnd ?? draft.length;
    const needsNewline = start > 0 && draft[start - 1] !== '\n';
    const snippet = needsNewline ? '\n- [ ] ' : '- [ ] ';
    const next = draft.slice(0, start) + snippet + draft.slice(end);
    setDraft(next);
    window.requestAnimationFrame(() => {
      el.focus();
      const pos = start + snippet.length;
      el.setSelectionRange(pos, pos);
      resizeComposer(el);
    });
  };

  const uploadInboxImages = async (files: File[]) => {
    const imgs = files.filter((f) => f.type.startsWith('image/'));
    if (imgs.length === 0) return;
    setUploadingImg(true);
    try {
      const added: PendingImage[] = [];
      for (const file of imgs) {
        const uploaded = await api.uploadBlob(file, file.name || 'inbox-image.png');
        added.push({ sha256: uploaded.sha256, name: file.name || 'image' });
      }
      setDraftImages((prev) => [...prev, ...added]);
      pushToast({
        kind: 'success',
        message: added.length === 1 ? 'Image attached' : `${added.length} images attached`,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Image upload failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setUploadingImg(false);
    }
  };

  const handleToggleTodoLine = async (item: InboxItem, lineIdx: number, nextChecked: boolean) => {
    const raw = (item.markdown || item.excerpt || '').replace(/\r\n/g, '\n').trim();
    const lines = raw.split('\n');
    if (lineIdx < 0 || lineIdx >= lines.length) return;
    lines[lineIdx] = lines[lineIdx].replace(/^(\s*[-*]\s+)\[[ xX]\](\s+)/, `$1[${nextChecked ? 'x' : ' '}]$2`);
    const nextMd = lines.join('\n');
    setItems((prev) => prev.map((it) => (it.id === item.id ? { ...it, markdown: nextMd } : it)));
    try {
      await api.updateNote(item.id, { markdown: nextMd });
    } catch (err) {
      pushToast({ kind: 'error', message: `Todo update failed: ${err instanceof Error ? err.message : String(err)}` });
      await loadInbox();
    }
  };

  const handleCapture = async () => {
    const title = draftTitle.trim();
    const bodyText = draft.trim();
    const imgBlock = draftImages.map((img) => `![${img.name}](mote-blob://${img.sha256})`).join('\n');
    const combinedContent = [bodyText, imgBlock].filter(Boolean).join('\n\n');
    if ((!combinedContent && !title) || capturing) return;
    setCapturing(true);
    try {
      const pendingTag = draftTagInput.replace(/^#/, '').trim();
      const tags = pendingTag && !draftTags.includes(pendingTag) ? [...draftTags, pendingTag] : draftTags;
      await api.captureInbox({
        title: title || undefined,
        content: combinedContent || title,
        tags,
        pinned: draftPinned,
      });
      setDraftTitle('');
      setDraft('');
      setDraftTags([]);
      setDraftTagInput('');
      setDraftPinned(false);
      setDraftImages([]);
      if (composerRef.current) composerRef.current.style.height = '34px';
      if (tab === 'stale') setTab('active');
      await Promise.all([loadInbox(), refreshWorkspace()]);
    } catch (err) {
      pushToast({ kind: 'error', message: `Capture failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setCapturing(false);
    }
  };

  const beginInlineEdit = (item: InboxItem) => {
    setCardMenu(null);
    setEditingId(item.id);
    setEditTitle(item.title || '');
    setEditBody((item.markdown || item.excerpt || '').replace(/\r\n/g, '\n'));
  };

  const cancelInlineEdit = () => {
    setEditingId(null);
    setEditTitle('');
    setEditBody('');
  };

  const saveInlineEdit = async (item: InboxItem) => {
    if (savingEdit) return;
    setSavingEdit(true);
    try {
      const nextTitle = editTitle.trim();
      const nextBody = editBody;
      await api.updateNote(item.id, { title: nextTitle, markdown: nextBody });
      setItems((prev) =>
        prev.map((it) => (it.id === item.id ? { ...it, title: nextTitle, markdown: nextBody, excerpt: nextBody } : it)),
      );
      setEditingId(null);
      await Promise.all([loadInbox(), refreshWorkspace()]);
    } catch (err) {
      pushToast({ kind: 'error', message: `Save failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setSavingEdit(false);
    }
  };

  const patchPolicy = async (patch: Partial<InboxPolicy>) => {
    if (!policy) return;
    const prev = policy;
    const next: InboxPolicy = { ...policy, ...patch, enabled: true };
    setPolicy(next);
    try {
      const saved = await api.updateInboxPolicy(next);
      setPolicy(saved);
      await loadInbox();
    } catch (err) {
      setPolicy(prev);
      pushToast({ kind: 'error', message: `Failed to update policy: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleRunSweep = async () => {
    setSweeping(true);
    try {
      const res = await api.sweepInbox(false);
      await Promise.all([loadInbox(), refreshWorkspace()]);
      const moved = (res.transitioned_ids || []).length;
      const trashed = (res.trashed_ids || []).length;
      pushToast({
        kind: 'info',
        message:
          moved === 0 && trashed === 0
            ? 'Inbox sweep complete — no items due for transition'
            : `Sweep complete: ${moved} moved to Stale, ${trashed} moved to Trash`,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Sweep failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setSweeping(false);
    }
  };

  const advanceFocusPast = (removedIds: Set<string>) => {
    setFocusedId((prev) => {
      if (!prev || !removedIds.has(prev)) return prev;
      const idx = orderedItems.findIndex((it) => it.id === prev);
      if (idx === -1) return null;
      for (let i = idx + 1; i < orderedItems.length; i++) {
        if (!removedIds.has(orderedItems[i].id)) return orderedItems[i].id;
      }
      for (let i = idx - 1; i >= 0; i--) {
        if (!removedIds.has(orderedItems[i].id)) return orderedItems[i].id;
      }
      return null;
    });
  };

  const handleSnooze = async (item: InboxItem) => {
    setCardMenu(null);
    try {
      const days = policy?.stale_after_days || 7;
      await api.snoozeInboxItem(item.id, days);
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({ kind: 'success', message: `Kept active for ${days} more days` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Snooze failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleToggleArchive = async (targets: InboxItem[], toStale: boolean) => {
    setCardMenu(null);
    if (targets.length === 0) return;
    const action = toStale ? 'archive' : 'restore_active';
    const undoAction = toStale ? 'restore_active' : 'archive';
    try {
      await Promise.all(targets.map((it) => api.triageInboxItem(it.id, { action })));
      if (tab !== 'all') {
        advanceFocusPast(new Set(targets.map((t) => t.id)));
      }
      setSelectedIds(new Set());
      setBatchMode(false);
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({
        kind: 'undo',
        message:
          targets.length === 1
            ? toStale
              ? 'Archived memo to Stale'
              : 'Restored memo to Active'
            : toStale
              ? `Archived ${targets.length} memos to Stale`
              : `Restored ${targets.length} memos to Active`,
        onUndo: async () => {
          await Promise.all(targets.map((it) => api.triageInboxItem(it.id, { action: undoAction })));
          await Promise.all([loadInbox(), refreshWorkspace()]);
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Update failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleToggleStar = async (targets: InboxItem[], nextPinned?: boolean) => {
    setCardMenu(null);
    if (targets.length === 0) return;
    const desired = nextPinned ?? !targets.every((t) => t.pinned);
    try {
      await Promise.all(targets.map((it) => api.updateNote(it.id, { pinned: desired })));
      if (targets.length > 1) {
        setSelectedIds(new Set());
        setBatchMode(false);
      }
      await Promise.all([loadInbox(), refreshWorkspace()]);
    } catch (err) {
      pushToast({ kind: 'error', message: `Star update failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handlePromoteMemory = async (targets: InboxItem[]) => {
    setCardMenu(null);
    if (targets.length === 0) return;
    try {
      await Promise.all(targets.map((it) => api.triageInboxItem(it.id, { action: 'promote_memory' })));
      advanceFocusPast(new Set(targets.map((t) => t.id)));
      setSelectedIds(new Set());
      setBatchMode(false);
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({
        kind: 'success',
        message:
          targets.length === 1
            ? 'Promoted memo to Agent Memory'
            : `Promoted ${targets.length} memos to Agent Memory`,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Promote failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleTrash = async (targets: InboxItem[]) => {
    setCardMenu(null);
    if (targets.length === 0) return;
    try {
      await Promise.all(targets.map((it) => api.deleteNote(it.id, false)));
      advanceFocusPast(new Set(targets.map((t) => t.id)));
      setSelectedIds(new Set());
      setBatchMode(false);
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({
        kind: 'undo',
        message:
          targets.length === 1 ? 'Moved memo to Trash' : `Moved ${targets.length} memos to Trash`,
        onUndo: async () => {
          await Promise.all(targets.map((it) => api.restoreNote(it.id)));
          await Promise.all([loadInbox(), refreshWorkspace()]);
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleTriageSelect = async (dest: InboxTriageDestination) => {
    if (!triageTargets || triageTargets.length === 0) return;
    const targets = triageTargets;
    setTriageTargets(null);

    if (dest.kind === 'memory') {
      await handlePromoteMemory(targets);
      return;
    }

    try {
      if (dest.kind === 'collection') {
        const snapshots = targets.map((it) => ({
          id: it.id,
          prevTitle: it.title || '',
          derivedTitle: !it.title?.trim() ? deriveCollectionRecordTitle(it) : undefined,
        }));
        await Promise.all(
          snapshots.map((s) =>
            api.triageInboxItem(s.id, {
              action: 'move',
              collection: dest.collectionId,
              title: s.derivedTitle,
            }),
          ),
        );
        advanceFocusPast(new Set(targets.map((t) => t.id)));
        setSelectedIds(new Set());
        setBatchMode(false);
        await Promise.all([loadInbox(), refreshWorkspace()]);
        pushToast({
          kind: 'undo',
          message:
            targets.length === 1
              ? `Added to ${dest.label}`
              : `Added ${targets.length} memos to ${dest.label}`,
          onUndo: async () => {
            await Promise.all(
              snapshots.map((s) =>
                api.updateNote(s.id, {
                  folder_id: SYS_FOLDER_INBOX_ID,
                  title: s.prevTitle,
                }),
              ),
            );
            await Promise.all([loadInbox(), refreshWorkspace()]);
          },
        });
      } else {
        await Promise.all(
          targets.map((it) =>
            api.triageInboxItem(it.id, {
              action: 'move',
              folder: dest.kind === 'folder' ? dest.folderId : undefined,
            }),
          ),
        );
        advanceFocusPast(new Set(targets.map((t) => t.id)));
        setSelectedIds(new Set());
        setBatchMode(false);
        await Promise.all([loadInbox(), refreshWorkspace()]);
        pushToast({
          kind: 'undo',
          message:
            targets.length === 1
              ? `Filed to ${dest.label}`
              : `Filed ${targets.length} memos to ${dest.label}`,
          onUndo: async () => {
            await Promise.all(
              targets.map((it) => api.updateNote(it.id, { folder_id: SYS_FOLDER_INBOX_ID })),
            );
            await Promise.all([loadInbox(), refreshWorkspace()]);
          },
        });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Move failed: ${err instanceof Error ? err.message : String(err)}` });
      throw err;
    }
  };

  const toggleSelectItem = (id: string, shiftKey = false) => {
    setBatchMode(true);
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (shiftKey && lastSelectedIdRef.current) {
        const startIdx = orderedItems.findIndex((it) => it.id === lastSelectedIdRef.current);
        const endIdx = orderedItems.findIndex((it) => it.id === id);
        if (startIdx !== -1 && endIdx !== -1) {
          const [lo, hi] = startIdx < endIdx ? [startIdx, endIdx] : [endIdx, startIdx];
          for (let i = lo; i <= hi; i++) next.add(orderedItems[i].id);
          return next;
        }
      }
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
    lastSelectedIdRef.current = id;
  };

  const selectedItems = useMemo(
    () => orderedItems.filter((it) => selectedIds.has(it.id)),
    [orderedItems, selectedIds],
  );

  // Desktop keyboard triage engine (J/K cursor, C capture, M move, E edit, Enter open, A archive, S star, F snooze, X select, Backspace trash, 1/2/3 tabs)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        commandPaletteOpen ||
        shortcutsOpen ||
        lintModalOpen ||
        triageTargets ||
        policyOpen ||
        cardMenu ||
        lightbox ||
        editingId
      ) {
        return;
      }

      if (e.key === 'Escape') {
        if (addingTag) {
          setAddingTag(false);
          setDraftTagInput('');
          return;
        }
        if (batchMode || selectedIds.size > 0) {
          e.preventDefault();
          setBatchMode(false);
          setSelectedIds(new Set());
          return;
        }
        if (focusedId) {
          e.preventDefault();
          setFocusedId(null);
          return;
        }
        return;
      }

      if (e.metaKey || e.ctrlKey || e.altKey) return;
      if (isEditableElement(e.target)) return;

      const key = e.key.toLowerCase();

      if (key === 'c') {
        e.preventDefault();
        composerRef.current?.focus();
        return;
      }

      if (key === '1') {
        e.preventDefault();
        setTab('active');
        return;
      }
      if (key === '2') {
        e.preventDefault();
        setTab('stale');
        return;
      }
      if (key === '3') {
        e.preventDefault();
        setTab('all');
        return;
      }

      if (orderedItems.length === 0) return;

      if (key === 'j' || e.key === 'ArrowDown') {
        e.preventDefault();
        const curIdx = focusedId ? orderedItems.findIndex((it) => it.id === focusedId) : -1;
        const nextIdx = curIdx < 0 ? 0 : Math.min(orderedItems.length - 1, curIdx + 1);
        const nextItem = orderedItems[nextIdx];
        setFocusedId(nextItem.id);
        if (e.shiftKey) {
          setBatchMode(true);
          setSelectedIds((prev) => {
            const next = new Set(prev);
            if (curIdx >= 0) next.add(orderedItems[curIdx].id);
            next.add(nextItem.id);
            return next;
          });
          lastSelectedIdRef.current = nextItem.id;
        }
        return;
      }

      if (key === 'k' || e.key === 'ArrowUp') {
        e.preventDefault();
        const curIdx = focusedId ? orderedItems.findIndex((it) => it.id === focusedId) : orderedItems.length;
        const nextIdx = Math.max(0, curIdx - 1);
        const nextItem = orderedItems[nextIdx];
        setFocusedId(nextItem.id);
        if (e.shiftKey) {
          setBatchMode(true);
          setSelectedIds((prev) => {
            const next = new Set(prev);
            if (curIdx < orderedItems.length) next.add(orderedItems[curIdx].id);
            next.add(nextItem.id);
            return next;
          });
          lastSelectedIdRef.current = nextItem.id;
        }
        return;
      }

      const activeItem = focusedId ? orderedItems.find((it) => it.id === focusedId) ?? null : null;

      if (key === 'x' && activeItem) {
        e.preventDefault();
        toggleSelectItem(activeItem.id, e.shiftKey);
        return;
      }

      if (key === 'm') {
        const targets = selectedItems.length > 0 ? selectedItems : activeItem ? [activeItem] : [];
        if (targets.length > 0) {
          e.preventDefault();
          setTriageTargets(targets);
        }
        return;
      }

      if (e.key === 'Backspace' || e.key === 'Delete') {
        const targets = selectedItems.length > 0 ? selectedItems : activeItem ? [activeItem] : [];
        if (targets.length > 0) {
          e.preventDefault();
          void handleTrash(targets);
        }
        return;
      }

      if (!activeItem) return;

      if (e.key === 'Enter') {
        e.preventDefault();
        navigate({ kind: 'note', noteId: activeItem.id });
      } else if (key === 'e') {
        e.preventDefault();
        beginInlineEdit(activeItem);
      } else if (key === 'a') {
        e.preventDefault();
        void handleToggleArchive([activeItem], activeItem.inbox_state !== 'stale');
      } else if (key === 's') {
        e.preventDefault();
        void handleToggleStar([activeItem]);
      } else if (key === 'f') {
        e.preventDefault();
        void handleSnooze(activeItem);
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    addingTag,
    batchMode,
    cardMenu,
    commandPaletteOpen,
    editingId,
    focusedId,
    lightbox,
    lintModalOpen,
    navigate,
    orderedItems,
    policyOpen,
    selectedIds,
    selectedItems,
    shortcutsOpen,
    triageTargets,
  ]);

  const handleWikiLinkClick = (target: string) => {
    const q = target.trim().toLowerCase();
    if (!q) return;
    const hit = (workspace?.notes || []).find(
      (n) => !n.deleted_at && (n.id === target || (n.title || '').trim().toLowerCase() === q),
    );
    if (hit) {
      navigate({ kind: 'note', noteId: hit.id });
    } else {
      pushToast({ kind: 'info', message: `Note “${target}” not found in workspace` });
    }
  };

  const allTagsInStream = useMemo(() => {
    const map = new Map<string, number>();
    for (const it of items) {
      for (const t of it.tags || []) {
        map.set(t, (map.get(t) || 0) + 1);
      }
    }
    return Array.from(map.entries())
      .sort((a, b) => b[1] - a[1])
      .slice(0, 12);
  }, [items]);

  const tagSuggestions = useMemo(() => {
    const q = draftTagInput.replace(/^#/, '').trim().toLowerCase();
    const seen = new Set(draftTags);
    const pool: string[] = [];
    for (const [t] of allTagsInStream) {
      if (!seen.has(t)) {
        seen.add(t);
        pool.push(t);
      }
    }
    for (const t of workspace?.tags || []) {
      const name = typeof t === 'string' ? t : t.label;
      if (name && !seen.has(name)) {
        seen.add(name);
        pool.push(name);
      }
    }
    const filtered = q ? pool.filter((t) => t.toLowerCase().includes(q)) : pool;
    return filtered.slice(0, 6);
  }, [allTagsInStream, draftTagInput, draftTags, workspace?.tags]);

  const openCardMenu = (item: InboxItem, e: React.MouseEvent<HTMLButtonElement>) => {
    e.stopPropagation();
    const rect = e.currentTarget.getBoundingClientRect();
    setCardMenu((prev) =>
      prev?.item.id === item.id
        ? null
        : {
            item,
            x: rect.right - 208,
            y: rect.bottom + 6,
          },
    );
  };

  const canCapture = Boolean(draft.trim() || draftTitle.trim() || draftImages.length > 0);
  const quickNoteHotkeyLabel =
    typeof window !== 'undefined' && window.moteDesktop?.isElectron
      ? formatAcceleratorDisplay(desktopSettings.quicknote_hotkey)
      : '';

  const topbarLeftNode = (
    <div className="flex min-w-0 max-w-full items-center gap-2">
      <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] max-w-full min-w-0 shrink items-center gap-1.5 rounded-full px-[12px] text-[12.5px]">
        <button
          type="button"
          title="Back to Workspace Home"
          onClick={() => navigate({ kind: 'home' })}
          className="rounded-full px-1.5 py-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] max-md:hidden cursor-pointer"
        >
          Workspace
        </button>
        <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)] max-md:hidden" />
        <Inbox className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
        <h1 className="m-0 text-[12.5px] font-semibold text-[var(--mote-fg)]">Inbox</h1>
      </div>
      {staleCount > 0 && tab !== 'stale' && (
        <button
          type="button"
          onClick={() => setTab('stale')}
          title="View stale memos"
          className="mote-glass-pill inline-flex h-[26px] items-center gap-1.5 rounded-full px-2.5 text-[11px] font-medium text-amber-600 hover:brightness-98 dark:text-amber-400 max-sm:hidden cursor-pointer"
        >
          <span className="h-1.5 w-1.5 rounded-full bg-amber-500" />
          {staleCount} stale
        </button>
      )}
    </div>
  );

  const topbarRightNode = (
    <div className="flex items-center gap-[4px]">
      <SegmentedGlassPill
        ariaLabel="Inbox filter"
        value={tab}
        onChange={(next) => setTab(next)}
        defaultButtonClass="px-3 max-sm:px-2 text-[12px] max-sm:text-[11.5px]"
        activeTextClass="font-medium text-[var(--mote-fg)]"
        inactiveTextClass="font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
        options={[
          { id: 'active', testId: 'inbox-tab-active', label: `Active${activeCount > 0 ? ` (${activeCount})` : ''}` },
          { id: 'stale', testId: 'inbox-tab-stale', label: `Stale${staleCount > 0 ? ` (${staleCount})` : ''}` },
          { id: 'all', testId: 'inbox-tab-all', label: 'All' },
        ]}
      />

      {(orderedItems.length > 0 || batchMode) && (
        <button
          type="button"
          data-testid="inbox-batch-toggle"
          aria-label={batchMode ? 'Exit batch selection' : 'Batch select memos'}
          title={batchMode ? 'Exit selection (Esc)' : 'Select memos for batch triage'}
          onClick={() => {
            if (batchMode) {
              setBatchMode(false);
              setSelectedIds(new Set());
            } else {
              setBatchMode(true);
            }
          }}
          className={`mote-glass-pill inline-flex h-[34px] items-center gap-1.5 rounded-full px-3 max-sm:w-[34px] max-sm:justify-center max-sm:px-0 text-[12px] font-medium transition-colors cursor-pointer ${
            batchMode
              ? 'text-[var(--mote-accent)]'
              : 'text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15'
          }`}
        >
          <CheckSquare className="h-3.5 w-3.5" />
          <span className="max-sm:hidden">{batchMode ? 'Done' : 'Select'}</span>
        </button>
      )}

      {/* Policy Popover Trigger */}
      <div ref={policyRef} className="relative">
        <button
          type="button"
          data-testid="inbox-policy-trigger"
          aria-label="Inbox policy"
          title="Configure Inbox auto-expiration policy"
          onClick={() => setPolicyOpen((v) => !v)}
          className={`mote-glass-pill inline-flex h-[34px] items-center gap-1.5 rounded-full px-3 max-sm:w-[34px] max-sm:justify-center max-sm:px-0 text-[12px] font-medium transition-colors cursor-pointer ${
            policyOpen ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15'
          }`}
        >
          <SlidersHorizontal className="h-3.5 w-3.5" />
          <span className="max-sm:hidden">Policy</span>
        </button>

        <AnimatedOverlay
          open={Boolean(policyOpen && policy)}
          variant="pop-in"
          testId="inbox-policy-popover"
          className="mote-glass-popover absolute right-0 top-full z-50 mt-2 w-[340px] max-w-[calc(100vw-24px)] rounded-[18px] p-4"
        >
          {policy && (
            <>
              <div className="mb-3 flex items-center justify-between">
                <span className="text-[13px] font-semibold text-[var(--mote-fg)]">Inbox Lifecycle</span>
                <span className="text-[11px] font-medium text-[var(--mote-muted)]">Always on</span>
              </div>

              {/* Visual 3-Step Timeline Diagram */}
              <div className="mb-4 flex items-center justify-between gap-1.5 rounded-[12px] bg-[var(--mote-wash-subtle)] px-3 py-2.5 text-[11px]">
                <div className="flex flex-col items-center">
                  <span className="rounded-full bg-[var(--mote-accent-soft)] px-2 py-0.5 font-semibold text-[var(--mote-accent)]">
                    Active
                  </span>
                </div>
                <div className="flex flex-1 flex-col items-center text-[10px] text-[var(--mote-muted)]">
                  <span>{`${policy.stale_after_days}d →`}</span>
                  <div className="mt-0.5 h-[1px] w-full bg-[var(--mote-border)]" />
                </div>
                <div className="flex flex-col items-center">
                  <span className="rounded-full bg-amber-500/14 px-2 py-0.5 font-semibold text-amber-600 dark:text-amber-400">
                    Stale
                  </span>
                </div>
                <div className="flex flex-1 flex-col items-center text-[10px] text-[var(--mote-muted)]">
                  <span>{`${policy.auto_delete_after_days}d →`}</span>
                  <div className="mt-0.5 h-[1px] w-full bg-[var(--mote-border)]" />
                </div>
                <div className="flex flex-col items-center">
                  <span className="rounded-full bg-rose-500/14 px-2 py-0.5 font-semibold text-rose-600 dark:text-rose-400">
                    Trash
                  </span>
                </div>
              </div>

              <div className="space-y-3 text-[12px]">
                <div>
                  <div className="mb-1.5 flex items-center justify-between text-[var(--mote-muted)]">
                    <span>Move Active → Stale after</span>
                  </div>
                  <SegmentedGlassPill
                    ariaLabel="Move Active to Stale after"
                    value={String(policy.stale_after_days)}
                    onChange={(next) => void patchPolicy({ stale_after_days: Number(next) })}
                    surfaceClassName="mote-segment-track"
                    className="w-full"
                    heightClass="h-[30px]"
                    defaultButtonClass="flex-1 text-[11.5px]"
                    options={STAGE1_PRESETS.map((p) => ({ id: String(p.value), label: p.label }))}
                  />
                </div>

                <div>
                  <div className="mb-1.5 flex items-center justify-between text-[var(--mote-muted)]">
                    <span>Move Stale → Trash after</span>
                  </div>
                  <SegmentedGlassPill
                    ariaLabel="Move Stale to Trash after"
                    value={String(policy.auto_delete_after_days)}
                    onChange={(next) => void patchPolicy({ auto_delete_after_days: Number(next) })}
                    surfaceClassName="mote-segment-track"
                    className="w-full"
                    heightClass="h-[30px]"
                    defaultButtonClass="flex-1 text-[11.5px]"
                    options={STAGE2_PRESETS.map((p) => ({ id: String(p.value), label: p.label }))}
                  />
                </div>

                <div className="space-y-2 border-t border-[var(--mote-border)] pt-2.5">
                  <div className="flex items-center justify-between">
                    <span className="text-[var(--mote-fg)]">Quick Note defaults to Inbox</span>
                    <PillSwitch
                      checked={policy.quick_note_default}
                      ariaLabel="Quick Note defaults to Inbox"
                      onChange={(quick_note_default) => void patchPolicy({ quick_note_default })}
                    />
                  </div>
                  <div className="flex items-center justify-between">
                    <span className="text-[var(--mote-fg)]">Starred memos never expire</span>
                    <PillSwitch
                      checked={policy.exempt_favorites}
                      ariaLabel="Starred memos never expire"
                      onChange={(exempt_favorites) => void patchPolicy({ exempt_favorites })}
                    />
                  </div>
                  <div className="flex items-center justify-between">
                    <span className="text-[var(--mote-fg)]">Editing resets timer</span>
                    <PillSwitch
                      checked={policy.reset_timer_on_edit}
                      ariaLabel="Editing resets timer"
                      onChange={(reset_timer_on_edit) => void patchPolicy({ reset_timer_on_edit })}
                    />
                  </div>
                </div>

                <div className="flex items-center justify-between border-t border-[var(--mote-border)] pt-2.5">
                  <span className="text-[11px] text-[var(--mote-muted)]">Filed notes are never expired</span>
                  <button
                    type="button"
                    disabled={sweeping}
                    title="Run auto-expiration check right now"
                    onClick={() => void handleRunSweep()}
                    className="inline-flex items-center gap-1 rounded-full bg-[var(--mote-wash-hover)] px-2.5 py-1 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)] cursor-pointer disabled:opacity-50"
                  >
                    <RefreshCw className={`h-3 w-3 ${sweeping ? 'animate-spin' : ''}`} />
                    <span>Sweep now</span>
                  </button>
                </div>
              </div>
            </>
          )}
        </AnimatedOverlay>
      </div>
    </div>
  );

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden">
      {useGlobalTopbar ? (
        <>
          <TopbarLeft>{topbarLeftNode}</TopbarLeft>
          <TopbarRight>{topbarRightNode}</TopbarRight>
        </>
      ) : (
        <div className="flex h-[52px] shrink-0 items-center justify-between border-b border-[var(--mote-border)] px-6 max-sm:px-3">
          {topbarLeftNode}
          {topbarRightNode}
        </div>
      )}

      <div
        data-mote-scroll="primary"
        className={`flex-1 overflow-y-auto px-6 max-sm:px-3.5 pb-20 ${useGlobalTopbar ? 'pt-[74px]' : 'pt-6'}`}
        style={{ scrollbarGutter: 'stable' }}
      >
        <div className="mx-auto w-full max-w-[740px] space-y-4">
          {/* Compact-by-Default Rich Capture Composer (0px focus jump, drag-drop images, list auto-continue) */}
          <div
            onDragOver={(e) => {
              if (Array.from(e.dataTransfer.types || []).includes('Files')) {
                e.preventDefault();
                setDragActive(true);
              }
            }}
            onDragLeave={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                setDragActive(false);
              }
            }}
            onDrop={(e) => {
              setDragActive(false);
              const files = Array.from(e.dataTransfer.files || []);
              if (files.some((f) => f.type.startsWith('image/'))) {
                e.preventDefault();
                void uploadInboxImages(files);
              }
            }}
            className={`mote-card mote-focus-card rounded-[20px] px-4 py-3 transition-colors ${
              dragActive ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)]/30' : ''
            }`}
          >
            <input
              type="text"
              data-testid="inbox-title-input"
              value={draftTitle}
              onChange={(e) => setDraftTitle(e.target.value)}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) {
                  e.preventDefault();
                  void handleCapture();
                } else if (e.key === 'Enter' && !e.shiftKey) {
                  e.preventDefault();
                  composerRef.current?.focus();
                } else if (e.key === 'Escape') {
                  e.currentTarget.blur();
                }
              }}
              placeholder="Title (optional)"
              className="mb-1 w-full bg-transparent text-[14px] font-semibold leading-snug text-[var(--mote-fg)] placeholder:font-normal placeholder:text-[var(--mote-muted)]/50 outline-none"
            />
            <textarea
              ref={composerRef}
              rows={1}
              data-testid="inbox-composer"
              value={draft}
              onChange={(e) => handleDraftChange(e.target.value)}
              onPaste={(e) => {
                const imgs = Array.from(e.clipboardData?.items || [])
                  .filter((i) => i.type.startsWith('image/'))
                  .map((i) => i.getAsFile())
                  .filter((f): f is File => Boolean(f));
                if (imgs.length > 0) {
                  e.preventDefault();
                  void uploadInboxImages(imgs);
                }
              }}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) {
                  e.preventDefault();
                  void handleCapture();
                } else if (e.key === 'Enter' && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) {
                  const el = e.currentTarget;
                  const res = applyMarkdownEnterContinuation(draft, el.selectionStart, el.selectionEnd);
                  if (res) {
                    e.preventDefault();
                    setDraft(res.nextValue);
                    window.requestAnimationFrame(() => {
                      el.setSelectionRange(res.nextCursor, res.nextCursor);
                      resizeComposer(el);
                    });
                  }
                } else if (e.key === 'Escape') {
                  e.currentTarget.blur();
                }
              }}
              placeholder="Capture a thought, checklist, or paste an image… (#tags supported)"
              className="min-h-[34px] w-full resize-none bg-transparent text-[14px] leading-[1.6] text-[var(--mote-fg)] placeholder:text-[var(--mote-muted)]/65 outline-none"
            />

            {/* Pending Image Thumbnail Strip (visual preview instead of raw blob hashes) */}
            {draftImages.length > 0 && (
              <div data-testid="inbox-draft-images" className="mt-2 flex flex-wrap items-center gap-2">
                {draftImages.map((img, idx) => (
                  <div
                    key={`${img.sha256}-${idx}`}
                    className="group/thumb relative h-[56px] w-[56px] overflow-hidden rounded-[10px] border border-[var(--mote-border)] bg-[var(--mote-wash-subtle)]"
                  >
                    <img
                      src={api.blobUrl(img.sha256)}
                      alt={img.name}
                      className="h-full w-full object-cover"
                    />
                    <button
                      type="button"
                      aria-label={`Remove ${img.name}`}
                      onClick={() => setDraftImages((prev) => prev.filter((_, i) => i !== idx))}
                      className="absolute top-1 right-1 inline-flex h-[18px] w-[18px] items-center justify-center rounded-full bg-black/65 text-white opacity-90 hover:bg-black cursor-pointer"
                    >
                      <X className="h-2.5 w-2.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}

            <div className="mt-1.5 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--mote-border)]/60 pt-2">
              <div className="relative flex flex-wrap items-center gap-1.5">
                {draftTags.map((t) => (
                  <span
                    key={t}
                    className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium ${tagColorClass(t)}`}
                  >
                    #{t}
                    <button
                      type="button"
                      title={`Remove #${t}`}
                      onClick={() => setDraftTags((prev) => prev.filter((x) => x !== t))}
                      className="opacity-60 hover:opacity-100 cursor-pointer"
                    >
                      <X className="h-2.5 w-2.5" />
                    </button>
                  </span>
                ))}
                {addingTag ? (
                  <div className="relative">
                    <input
                      autoFocus
                      value={draftTagInput}
                      onChange={(e) => setDraftTagInput(e.target.value)}
                      onBlur={() => {
                        window.setTimeout(() => commitTagDraft(), 120);
                      }}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ',') {
                          e.preventDefault();
                          commitTagDraft();
                        } else if (e.key === 'Escape') {
                          setDraftTagInput('');
                          setAddingTag(false);
                        }
                      }}
                      placeholder="tag…"
                      className="mote-field-pill mote-pop-in w-24 px-2.5 py-0.5 text-[11.5px]"
                    />
                    {tagSuggestions.length > 0 && (
                      <div className="mote-glass-popover absolute left-0 top-full z-40 mt-1 flex min-w-[140px] flex-col rounded-[12px] p-1">
                        {tagSuggestions.map((t) => (
                          <button
                            key={t}
                            type="button"
                            onMouseDown={(e) => {
                              e.preventDefault();
                              commitTagDraft(t);
                            }}
                            className="flex items-center gap-1 rounded-[8px] px-2 py-1 text-left text-[11.5px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                          >
                            <span className="opacity-55">#</span>
                            <span className="truncate">{t}</span>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                ) : (
                  <button
                    type="button"
                    title="Add tag to memo"
                    onClick={() => setAddingTag(true)}
                    className="inline-flex h-[24px] items-center gap-1 rounded-full px-2 text-[11.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <Hash className="h-3 w-3" />
                    <span>Tag</span>
                  </button>
                )}

                <button
                  type="button"
                  title="Insert checklist item"
                  aria-label="Insert checklist item"
                  onClick={insertChecklistAtCursor}
                  className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                >
                  <ListTodo className="h-3.5 w-3.5" />
                </button>

                <input
                  ref={fileInputRef}
                  type="file"
                  accept="image/*"
                  multiple
                  className="hidden"
                  onChange={(e) => {
                    const files = Array.from(e.target.files || []);
                    if (files.length > 0) void uploadInboxImages(files);
                    e.target.value = '';
                  }}
                />
                <button
                  type="button"
                  disabled={uploadingImg}
                  title={`Attach image (or paste with ${modKey('CmdOrCtrl+V')})`}
                  aria-label="Attach image"
                  onClick={() => fileInputRef.current?.click()}
                  className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer disabled:opacity-45"
                >
                  <ImagePlus className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  title={draftPinned ? 'Starred (exempt from expiration)' : 'Star to exempt from expiration'}
                  aria-label={draftPinned ? 'Remove star' : 'Star memo'}
                  onClick={() => setDraftPinned((v) => !v)}
                  className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-full transition-colors cursor-pointer ${
                    draftPinned
                      ? 'bg-amber-500/15 text-amber-500'
                      : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
                  }`}
                >
                  <Star className="h-3.5 w-3.5" fill={draftPinned ? 'currentColor' : 'none'} />
                </button>
              </div>

              <button
                type="button"
                data-testid="inbox-capture-btn"
                title={`Capture memo (${modKey('CmdOrCtrl+↵')})`}
                disabled={!canCapture || capturing}
                onClick={() => void handleCapture()}
                className="inline-flex items-center gap-1.5 rounded-full bg-[var(--mote-accent)] px-3.5 py-1.5 text-[12px] font-medium text-white shadow-sm transition-opacity hover:opacity-92 disabled:opacity-40 cursor-pointer disabled:cursor-not-allowed"
              >
                <Plus className="h-3.5 w-3.5" />
                <span>{capturing ? 'Saving…' : 'Capture'}</span>
                <span className="ml-0.5 text-[10.5px] opacity-80 max-md:hidden">{modKey('CmdOrCtrl+↵')}</span>
              </button>
            </div>
          </div>

          {/* Optional Tag Filter Bar */}
          {(allTagsInStream.length > 0 || tagFilter) && (
            <div className="flex flex-wrap items-center gap-1.5">
              {tagFilter && (
                <button
                  type="button"
                  onClick={() => setTagFilter('')}
                  className="inline-flex items-center gap-1 rounded-full bg-[var(--mote-accent)] px-2.5 py-0.5 text-[11.5px] font-medium text-white cursor-pointer"
                >
                  #{tagFilter}
                  <X className="h-3 w-3" />
                </button>
              )}
              {allTagsInStream
                .filter(([t]) => t !== tagFilter)
                .map(([t, cnt]) => (
                  <button
                    key={t}
                    type="button"
                    onClick={() => setTagFilter(t)}
                    className="inline-flex items-center gap-1 rounded-full border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-0.5 text-[11.5px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    #{t}
                    <span className="opacity-60">{cnt}</span>
                  </button>
                ))}
            </div>
          )}

          {/* Day-Grouped Timeline Stream */}
          {loading ? (
            <div className="py-12 text-center text-[13px] text-[var(--mote-muted)]">Loading Inbox…</div>
          ) : orderedItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-16 text-center">
              <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-full bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]">
                <Inbox className="h-5 w-5" />
              </div>
              <div className="text-[14px] font-semibold text-[var(--mote-fg)]">
                {tagFilter
                  ? `No memos tagged #${tagFilter}`
                  : tab === 'stale'
                    ? 'No Stale Memos'
                    : 'Inbox Zero'}
              </div>
              <p className="mt-1 max-w-[360px] text-[12.5px] text-[var(--mote-muted)]">
                {tagFilter
                  ? 'Clear the tag filter to view other memos in Inbox.'
                  : tab === 'stale'
                    ? 'Everything you captured has been filed or is still fresh.'
                    : quickNoteHotkeyLabel
                      ? `Capture quick thoughts above or press ${quickNoteHotkeyLabel} anywhere. File keepers into a Folder or Collection anytime.`
                      : 'Capture quick thoughts above. File keepers into a Folder or Collection anytime.'}
              </p>
              <div className="mt-4 flex items-center gap-2">
                {tagFilter ? (
                  <button
                    type="button"
                    onClick={() => setTagFilter('')}
                    className="mote-glass-pill rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                  >
                    Clear filter
                  </button>
                ) : tab === 'stale' && activeCount > 0 ? (
                  <button
                    type="button"
                    onClick={() => setTab('active')}
                    className="mote-glass-pill rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                  >
                    View Active ({activeCount})
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={() => composerRef.current?.focus()}
                    className="mote-glass-pill rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                  >
                    Write a memo
                  </button>
                )}
              </div>
            </div>
          ) : (
            <div key={`${tab}:${tagFilter}`} className="mote-view-in space-y-5">
              {timelineGroups.map((group) => (
                <section key={group.key} data-testid={`inbox-group-${group.key}`} className="space-y-2.5">
                  <div className="flex items-center gap-2 px-1">
                    {group.kind === 'starred' ? (
                      <Star className="h-3 w-3 shrink-0 text-amber-500" fill="currentColor" />
                    ) : (
                      <span className="h-[6px] w-[6px] shrink-0 rounded-full bg-[var(--mote-accent)]/65" />
                    )}
                    <h2 className="m-0 text-[12px] font-semibold tracking-tight text-[var(--mote-fg)]/85">
                      {group.label}
                    </h2>
                    {group.subtitle && (
                      <span className="text-[11px] text-[var(--mote-muted)]/80">{group.subtitle}</span>
                    )}
                    <span className="rounded-full bg-[var(--mote-wash-subtle)] px-1.5 py-[0.5px] text-[10.5px] tabular-nums text-[var(--mote-muted)]">
                      {group.items.length}
                    </span>
                    <div className="h-px flex-1 bg-[var(--mote-border)]/65" />
                  </div>

                  <div className="space-y-2.5 sm:border-l sm:border-[var(--mote-border)]/70 sm:pl-3.5">
                    {group.items.map((item) => {
                      const isStale = item.inbox_state === 'stale';
                      const lifecycleBadge = describeInboxLifecycle(item);
                      const isEditing = editingId === item.id;
                      const isSelected = selectedIds.has(item.id);
                      const isFocused = focusedId === item.id;
                      const cardTime = formatInboxCardTime(item.created_at || item.updated_at);
                      const fullDateTooltip = item.created_at
                        ? new Date(item.created_at).toLocaleString()
                        : undefined;

                      return (
                        <article
                          key={item.id}
                          ref={(el) => {
                            if (el) cardRefs.current.set(item.id, el);
                            else cardRefs.current.delete(item.id);
                          }}
                          data-testid="inbox-card"
                          data-focused={isFocused ? 'true' : undefined}
                          data-selected={isSelected ? 'true' : undefined}
                          onMouseEnter={() => void prefetchNote(item.id)}
                          className={`mote-card mote-focus-card group rounded-[18px] px-4 py-3.5 transition-colors ${
                            isSelected
                              ? 'border-[var(--mote-accent)]/65 bg-[var(--mote-accent-soft)]/25'
                              : isFocused
                                ? 'ring-2 ring-[var(--mote-accent)]/50'
                                : isStale && !isEditing
                                  ? 'border-amber-500/35 hover:border-amber-500/60 dark:border-amber-400/30 dark:hover:border-amber-400/55'
                                  : ''
                          }`}
                        >
                          {/* Card Header: selection + calm timestamp + optional gentle badge + compact 0pt-jitter action rail */}
                          <div className="mb-1.5 flex min-h-[26px] items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-2 text-[11.5px] text-[var(--mote-muted)]">
                              <div
                                onClick={(e) => {
                                  e.stopPropagation();
                                  toggleSelectItem(item.id, e.shiftKey);
                                }}
                                className={`flex shrink-0 items-center transition-opacity ${
                                  batchMode || isSelected
                                    ? 'opacity-100'
                                    : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100 max-md:hidden'
                                }`}
                              >
                                <Checkbox
                                  checked={isSelected}
                                  onChange={() => {}}
                                  aria-label={`Select ${item.title || 'memo'}`}
                                />
                              </div>

                              <span title={fullDateTooltip} className="whitespace-nowrap tabular-nums">
                                {cardTime}
                              </span>

                              {item.pinned && (
                                <button
                                  type="button"
                                  title="Starred — exempt from auto-expiration (click to unstar)"
                                  aria-label="Unstar memo"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    void handleToggleStar([item], false);
                                  }}
                                  className="inline-flex shrink-0 items-center text-amber-500 hover:opacity-80 cursor-pointer"
                                >
                                  <Star className="h-3 w-3" fill="currentColor" />
                                </button>
                              )}

                              {lifecycleBadge && (
                                <span
                                  data-testid="inbox-lifecycle-badge"
                                  className={`inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-[1px] text-[10.5px] font-medium whitespace-nowrap ${
                                    lifecycleBadge.tone === 'stale'
                                      ? 'bg-amber-500/14 text-amber-700 dark:text-amber-300'
                                      : 'bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]'
                                  }`}
                                >
                                  {lifecycleBadge.tone === 'stale' && <Archive className="h-2.5 w-2.5" />}
                                  <span>{lifecycleBadge.label}</span>
                                </span>
                              )}
                            </div>

                            {isEditing ? (
                              <div className="mote-fade-in flex shrink-0 items-center gap-1">
                                <button
                                  type="button"
                                  title="Open in full editor"
                                  aria-label="Open in full editor"
                                  onClick={() => navigate({ kind: 'note', noteId: item.id })}
                                  className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                                >
                                  <ExternalLink className="h-3.5 w-3.5" />
                                </button>
                                <button
                                  type="button"
                                  title="Cancel editing (Esc)"
                                  onClick={cancelInlineEdit}
                                  className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                                >
                                  Cancel
                                </button>
                                <button
                                  type="button"
                                  data-testid="inbox-inline-save"
                                  title={`Save changes (${modKey('CmdOrCtrl+↵')})`}
                                  disabled={savingEdit}
                                  onClick={() => void saveInlineEdit(item)}
                                  className="inline-flex h-[24px] items-center gap-1 rounded-full bg-[var(--mote-accent)] px-2.5 text-[11.5px] font-medium text-white hover:opacity-92 disabled:opacity-50 cursor-pointer"
                                >
                                  <span>{savingEdit ? 'Saving…' : 'Save'}</span>
                                  <span className="text-[10px] opacity-80 max-md:hidden">{modKey('CmdOrCtrl+↵')}</span>
                                </button>
                              </div>
                            ) : (
                              <div
                                className={`flex shrink-0 items-center gap-0.5 transition-opacity duration-[var(--mote-dur-hover)] ${
                                  isFocused || cardMenu?.item.id === item.id
                                    ? 'opacity-100'
                                    : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100 max-md:opacity-100'
                                }`}
                              >
                                <button
                                  type="button"
                                  aria-label="Move"
                                  data-testid="inbox-move-btn"
                                  title="File to Folder, Collection, or Memory (M)"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setTriageTargets([item]);
                                  }}
                                  className="inline-flex h-[24px] items-center gap-1 rounded-[7px] px-2 max-sm:w-[26px] max-sm:justify-center max-sm:px-0 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                                >
                                  <FolderInput className="h-3.5 w-3.5" />
                                  <span className="max-sm:hidden">Move</span>
                                </button>

                                <button
                                  type="button"
                                  title="Edit title and content inline (E)"
                                  aria-label="Edit memo"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    beginInlineEdit(item);
                                  }}
                                  className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                                >
                                  <Pencil className="h-3.5 w-3.5" />
                                </button>

                                {isStale ? (
                                  <button
                                    type="button"
                                    title="Restore to Active (A)"
                                    aria-label="Restore to Active"
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      void handleToggleArchive([item], false);
                                    }}
                                    className="inline-flex h-[24px] items-center gap-1 rounded-[7px] px-2 max-sm:hidden text-[11.5px] font-medium text-amber-600 hover:bg-amber-500/12 dark:text-amber-400 cursor-pointer"
                                  >
                                    <RotateCcw className="h-3 w-3" />
                                    <span>Keep</span>
                                  </button>
                                ) : (
                                  <button
                                    type="button"
                                    title={item.pinned ? 'Unstar (S)' : 'Star — exempt from expiration (S)'}
                                    aria-label={item.pinned ? 'Unstar' : 'Star (exempt from expiration)'}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      void handleToggleStar([item]);
                                    }}
                                    className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] hover:bg-[var(--mote-wash-hover)] max-sm:hidden cursor-pointer ${
                                      item.pinned ? 'text-amber-500' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                                    }`}
                                  >
                                    <Star
                                      key={item.pinned ? 'starred' : 'unstarred'}
                                      className={`h-3.5 w-3.5 ${item.pinned ? 'mote-icon-pop' : ''}`}
                                      fill={item.pinned ? 'currentColor' : 'none'}
                                    />
                                  </button>
                                )}

                                <button
                                  type="button"
                                  title="Move to Trash (⌫)"
                                  aria-label="Move to Trash"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    void handleTrash([item]);
                                  }}
                                  className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-rose-500/12 hover:text-rose-500 max-sm:hidden cursor-pointer"
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </button>

                                <button
                                  type="button"
                                  title="More actions"
                                  aria-label="More actions"
                                  onClick={(e) => openCardMenu(item, e)}
                                  className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                                >
                                  <MoreHorizontal className="h-3.5 w-3.5" />
                                </button>
                              </div>
                            )}
                          </div>

                          {/* Seamless Inline Editor OR Rich Markdown Body */}
                          {isEditing ? (
                            <div
                              className="mote-fade-in space-y-1.5"
                              onKeyDown={(e) => {
                                if (e.key === 'Escape') {
                                  e.preventDefault();
                                  e.stopPropagation();
                                  cancelInlineEdit();
                                } else if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) {
                                  e.preventDefault();
                                  void saveInlineEdit(item);
                                }
                              }}
                            >
                              <input
                                type="text"
                                autoFocus
                                data-testid="inbox-inline-title"
                                value={editTitle}
                                onChange={(e) => setEditTitle(e.target.value)}
                                onKeyDown={(e) => {
                                  if (e.key === 'Enter' && !e.shiftKey && !e.metaKey && !e.ctrlKey) {
                                    e.preventDefault();
                                    const ta = e.currentTarget.parentElement?.querySelector('textarea');
                                    ta?.focus();
                                  }
                                }}
                                placeholder="Title (optional)"
                                className="w-full bg-transparent text-[14px] font-semibold leading-snug text-[var(--mote-fg)] placeholder:font-normal placeholder:text-[var(--mote-muted)]/55 outline-none"
                              />
                              <textarea
                                data-testid="inbox-inline-body"
                                rows={Math.max(2, Math.min(12, editBody.split('\n').length))}
                                value={editBody}
                                onChange={(e) => setEditBody(e.target.value)}
                                onKeyDown={(e) => {
                                  if (e.key === 'Enter' && !e.shiftKey && !e.metaKey && !e.ctrlKey && !e.altKey) {
                                    const el = e.currentTarget;
                                    const res = applyMarkdownEnterContinuation(editBody, el.selectionStart, el.selectionEnd);
                                    if (res) {
                                      e.preventDefault();
                                      setEditBody(res.nextValue);
                                      window.requestAnimationFrame(() => {
                                        el.setSelectionRange(res.nextCursor, res.nextCursor);
                                      });
                                    }
                                  }
                                }}
                                placeholder="Write your memo…"
                                className="w-full resize-none bg-transparent text-[13.5px] leading-[1.6] text-[var(--mote-fg)]/92 placeholder:text-[var(--mote-muted)]/55 outline-none"
                              />
                            </div>
                          ) : (
                            <div
                              onClick={(e) => {
                                if (batchMode) {
                                  toggleSelectItem(item.id, e.shiftKey);
                                } else {
                                  navigate({ kind: 'note', noteId: item.id });
                                }
                              }}
                              className="cursor-pointer space-y-1.5"
                            >
                              {item.title && (
                                <div className="text-[14.5px] font-semibold leading-snug text-[var(--mote-fg)]">
                                  {item.title}
                                </div>
                              )}
                              <InboxMarkdown
                                markdown={item.markdown || item.excerpt || ''}
                                blobUrl={(sha) => api.blobUrl(sha)}
                                onToggleTodo={(lineIdx, nextChecked) => void handleToggleTodoLine(item, lineIdx, nextChecked)}
                                onTagClick={(t) => setTagFilter(t)}
                                onWikiLinkClick={handleWikiLinkClick}
                                onImageClick={(images, index) => setLightbox({ images, index })}
                              />
                            </div>
                          )}

                          {/* Tags row */}
                          {item.tags && item.tags.length > 0 && (
                            <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
                              {item.tags.map((t) => (
                                <button
                                  key={t}
                                  type="button"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setTagFilter(t);
                                  }}
                                  className={`rounded-full px-2 py-0.5 text-[11px] font-medium cursor-pointer ${tagColorClass(t)}`}
                                >
                                  #{t}
                                </button>
                              ))}
                            </div>
                          )}
                        </article>
                      );
                    })}
                  </div>
                </section>
              ))}
            </div>
          )}
        </div>
      </div>

      {/* Viewport-Clamped Card Overflow Menu (⋯) */}
      {cardMenu &&
        createPortal(
          <div
            ref={cardMenuRef}
            data-testid="inbox-card-menu"
            style={{
              left: Math.max(8, Math.min(cardMenu.x, window.innerWidth - 220)),
              top: Math.max(56, Math.min(cardMenu.y, window.innerHeight - 250)),
            }}
            className="mote-glass-popover mote-pop-in fixed z-[70] w-[208px] rounded-[16px] p-1.5 text-[12.5px]"
          >
            <button
              type="button"
              onClick={() => {
                const id = cardMenu.item.id;
                setCardMenu(null);
                navigate({ kind: 'note', noteId: id });
              }}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <ExternalLink className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              <span>Open in Note Editor</span>
            </button>
            <button
              type="button"
              onClick={() => void handleToggleArchive([cardMenu.item], cardMenu.item.inbox_state !== 'stale')}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              {cardMenu.item.inbox_state === 'stale' ? (
                <>
                  <RotateCcw className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  <span>Restore to Active</span>
                </>
              ) : (
                <>
                  <Archive className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                  <span>Archive to Stale</span>
                </>
              )}
            </button>
            <button
              type="button"
              onClick={() => void handleSnooze(cardMenu.item)}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Clock className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              <span>Snooze (+{policy?.stale_after_days || 7}d)</span>
            </button>
            <button
              type="button"
              onClick={() => void handlePromoteMemory([cardMenu.item])}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Brain className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              <span>Promote to Memory</span>
            </button>
            <button
              type="button"
              onClick={() => {
                const id = cardMenu.item.id;
                setCardMenu(null);
                toggleSelectItem(id, false);
              }}
              className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <CheckSquare className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              <span>{selectedIds.has(cardMenu.item.id) ? 'Deselect' : 'Select'}</span>
            </button>

            {/* Mobile-only items (hidden in inline card rail on < 640px to keep card header uncluttered) */}
            <button
              type="button"
              onClick={() => void handleToggleStar([cardMenu.item])}
              className="hidden max-sm:flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <Star className="h-3.5 w-3.5 text-[var(--mote-muted)]" fill={cardMenu.item.pinned ? 'currentColor' : 'none'} />
              <span>{cardMenu.item.pinned ? 'Unstar' : 'Star (Exempt)'}</span>
            </button>
            <div className="my-1 hidden max-sm:block border-t border-[var(--mote-border)]" />
            <button
              type="button"
              onClick={() => void handleTrash([cardMenu.item])}
              className="hidden max-sm:flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-danger)] hover:bg-red-500/10 cursor-pointer"
            >
              <Trash2 className="h-3.5 w-3.5" />
              <span>Move to Trash</span>
            </button>
          </div>,
          document.body,
        )}

      {/* Floating Bottom-Center Batch Triage Bar */}
      {createPortal(
        <AnimatedOverlay
          open={batchMode}
          variant="pop-up"
          testId="inbox-batch-bar"
          className="mote-glass-popover fixed bottom-[20px] left-1/2 z-[60] flex max-w-[calc(100vw-20px)] -translate-x-1/2 items-center gap-2 overflow-x-auto rounded-full px-3.5 py-1.5 text-[12.5px] whitespace-nowrap max-sm:gap-1 max-sm:px-2.5 max-sm:text-[11.5px]"
        >
          <span className="shrink-0 font-semibold tabular-nums text-[var(--mote-fg)]">
            {selectedIds.size}
            <span className="max-sm:hidden"> selected</span>
          </span>
          <div className="h-3.5 w-px shrink-0 bg-[var(--mote-border)]" />
          <button
            type="button"
            aria-label="Move selected"
            disabled={selectedItems.length === 0}
            onClick={() => setTriageTargets(selectedItems)}
            className="inline-flex h-[28px] shrink-0 items-center gap-1 rounded-full px-2.5 max-sm:px-2 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer"
          >
            <FolderInput className="h-3.5 w-3.5" />
            <span className="max-sm:hidden">Move</span>
          </button>
          <button
            type="button"
            aria-label={tab === 'stale' ? 'Restore selected' : 'Archive selected'}
            disabled={selectedItems.length === 0}
            onClick={() => void handleToggleArchive(selectedItems, tab !== 'stale')}
            className="inline-flex h-[28px] shrink-0 items-center gap-1 rounded-full px-2.5 max-sm:px-2 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer"
          >
            {tab === 'stale' ? <RotateCcw className="h-3.5 w-3.5" /> : <Archive className="h-3.5 w-3.5" />}
            <span className="max-sm:hidden">{tab === 'stale' ? 'Restore' : 'Archive'}</span>
          </button>
          <button
            type="button"
            aria-label="Star selected"
            disabled={selectedItems.length === 0}
            onClick={() => void handleToggleStar(selectedItems)}
            className="inline-flex h-[28px] shrink-0 items-center gap-1 rounded-full px-2.5 max-sm:px-2 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer"
          >
            <Star className="h-3.5 w-3.5" />
            <span className="max-sm:hidden">Star</span>
          </button>
          <button
            type="button"
            aria-label="Trash selected"
            disabled={selectedItems.length === 0}
            onClick={() => void handleTrash(selectedItems)}
            className="inline-flex h-[28px] shrink-0 items-center gap-1 rounded-full px-2.5 max-sm:px-2 font-medium text-[var(--mote-danger)] hover:bg-red-500/12 disabled:opacity-35 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" />
            <span className="max-sm:hidden">Trash</span>
          </button>
          <div className="h-3.5 w-px shrink-0 bg-[var(--mote-border)]" />
          <button
            type="button"
            onClick={() => setSelectedIds(new Set(orderedItems.map((it) => it.id)))}
            className="inline-flex h-[28px] shrink-0 items-center rounded-full px-2 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <span className="max-sm:hidden">Select </span>All
          </button>
          <button
            type="button"
            onClick={() => {
              setSelectedIds(new Set());
              setBatchMode(false);
            }}
            className="inline-flex h-[28px] shrink-0 items-center rounded-full border border-[var(--mote-border-strong)] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
          >
            Cancel
          </button>
        </AnimatedOverlay>,
        document.body,
      )}

      {/* Unified Folder / Collection / Memory Triage Modal */}
      {triageTargets && triageTargets.length > 0 && (
        <InboxTriageModal
          title={
            triageTargets.length === 1
              ? `File “${triageTargets[0].title || 'Memo'}”`
              : `File ${triageTargets.length} memos`
          }
          onClose={() => setTriageTargets(null)}
          onSelect={handleTriageSelect}
        />
      )}

      {/* Frosted Image Lightbox */}
      {lightbox &&
        createPortal(
          <div
            data-testid="inbox-lightbox"
            onClick={() => setLightbox(null)}
            className="mote-scrim mote-fade-in fixed inset-0 z-[85] flex items-center justify-center p-6"
          >
            <div
              onClick={(e) => e.stopPropagation()}
              className="relative flex max-h-[88vh] max-w-[92vw] flex-col items-center gap-3"
            >
              <img
                src={lightbox.images[lightbox.index]?.src}
                alt={lightbox.images[lightbox.index]?.alt || 'attachment'}
                className="max-h-[80vh] max-w-[88vw] rounded-[16px] border border-white/15 object-contain shadow-2xl"
              />
              <div className="mote-glass-pill flex items-center gap-2 rounded-full px-3 py-1 text-[12px] text-[var(--mote-fg)]">
                {lightbox.images.length > 1 && (
                  <button
                    type="button"
                    aria-label="Previous image"
                    onClick={() =>
                      setLightbox((prev) =>
                        prev ? { ...prev, index: (prev.index - 1 + prev.images.length) % prev.images.length } : null,
                      )
                    }
                    className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                  >
                    <ChevronLeft className="h-3.5 w-3.5" />
                  </button>
                )}
                <span className="max-w-[260px] truncate">
                  {lightbox.images[lightbox.index]?.alt || 'Image'}
                  {lightbox.images.length > 1 ? ` (${lightbox.index + 1}/${lightbox.images.length})` : ''}
                </span>
                {lightbox.images.length > 1 && (
                  <button
                    type="button"
                    aria-label="Next image"
                    onClick={() =>
                      setLightbox((prev) =>
                        prev ? { ...prev, index: (prev.index + 1) % prev.images.length } : null,
                      )
                    }
                    className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                  >
                    <ChevronRight className="h-3.5 w-3.5" />
                  </button>
                )}
                <button
                  type="button"
                  aria-label="Close lightbox"
                  onClick={() => setLightbox(null)}
                  className="ml-1 inline-flex h-[24px] w-[24px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
}

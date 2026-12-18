import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Archive, CheckSquare, ChevronRight, ExternalLink, FolderInput, Hash, ImagePlus, Inbox,
  ListTodo, MoreHorizontal, Pencil, Plus, RotateCcw, SlidersHorizontal, Star, Trash2, X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import {
  clearWarmInboxCache,
  prefetchInbox,
  warmInboxCache,
  type InboxStreamCacheEntry as InboxStream,
} from '../state/viewWarmCaches';

export { clearWarmInboxCache, prefetchInbox };
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { SegmentedGlassPill } from '../components/SegmentedGlassPill';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { Checkbox } from '../components/Checkbox';
import { modKey, tagColorClass } from '../utils/format';
import { formatAcceleratorDisplay } from '../utils/shortcuts';
import type { InboxItem, InboxPolicy } from '../types/mote';
import { SYS_FOLDER_INBOX_ID } from '../types/mote';
import {
  applyMarkdownEnterContinuation, deriveCollectionRecordTitle, describeInboxLifecycle,
  formatInboxCardTime, groupInboxItemsByTimeline, sortInboxItemsForHydration,
} from './inbox/inboxUtils';
import { InboxMarkdown, type InboxImageAsset } from './inbox/InboxMarkdown';
import { InboxTriageModal, type InboxTriageDestination } from './inbox/InboxTriageModal';
import { InboxCardMenu, InboxLightbox, InboxPolicyPopover } from './inbox/InboxOverlays';

type InboxFilterTab = 'active' | 'stale' | 'all';
interface DraftState { title: string; body: string; tags: string[]; tagInput: string; addingTag: boolean; pinned: boolean; images: Array<{ sha256: string; name: string }> }
interface EditState { id: string; title: string; body: string; saving: boolean }

const EMPTY_DRAFT: DraftState = { title: '', body: '', tags: [], tagInput: '', addingTag: false, pinned: false, images: [] };
const TAB_KEYS: Record<string, InboxFilterTab> = { '1': 'active', '2': 'stale', '3': 'all' };

const isEditable = (t: EventTarget | null) =>
  t instanceof HTMLElement && (['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName) || t.isContentEditable || Boolean(t.closest('.ProseMirror')));

function handleListEnter(e: React.KeyboardEvent<HTMLTextAreaElement>, val: string, setVal: (v: string) => void, onResize?: (el: HTMLTextAreaElement) => void) {
  if (e.key !== 'Enter' || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return;
  const el = e.currentTarget, res = applyMarkdownEnterContinuation(val, el.selectionStart, el.selectionEnd);
  if (!res) return;
  e.preventDefault();
  setVal(res.nextValue);
  window.requestAnimationFrame(() => { el.setSelectionRange(res.nextCursor, res.nextCursor); onResize?.(el); });
}

export default function InboxView({ useGlobalTopbar = false, isActivePane = true }: { useGlobalTopbar?: boolean; isActivePane?: boolean }) {
  const { api, workspace, desktopSettings, sseTick, commandPaletteOpen, shortcutsOpen, lintModalOpen, navigate, refreshWorkspace, pushToast, prefetchNote } = useWorkspace();
  const apiBase = api.getBaseUrl();

  const [tab, setTab] = useState<InboxFilterTab>('active');
  const [tagFilter, setTagFilter] = useState('');
  const cacheKey = `${apiBase}::${tab}::${tagFilter}`;

  const hydrate = (): InboxStream => {
    let activeCount = 0, staleCount = 0;
    const mapped: InboxItem[] = [];
    for (const n of workspace?.notes || []) {
      if (n.deleted_at || n.effective_hidden || n.database_id || n.folder_id !== SYS_FOLDER_INBOX_ID) continue;
      const st = n.inbox_state === 'stale' ? 'stale' : 'active';
      if (st === 'stale') staleCount++; else activeCount++;
      if ((tab !== 'all' && st !== tab) || (tagFilter && !(n.tags || []).includes(tagFilter))) continue;
      mapped.push({ ...n, inbox_state: st, markdown: n.excerpt || '', age_days: Math.max(0, Math.floor((Date.now() - (n.created_at || n.updated_at || Date.now())) / 86_400_000)), exempt: Boolean(n.pinned) });
    }
    return { items: sortInboxItemsForHydration(mapped), activeCount, staleCount, policy: null };
  };

  const [stream, setStream] = useState<InboxStream>(() => warmInboxCache.get(cacheKey) ?? hydrate());
  const [isSummaryHydrated, setIsSummaryHydrated] = useState<boolean>(() => !warmInboxCache.has(cacheKey));
  const [loading, setLoading] = useState(() => !warmInboxCache.has(cacheKey) && !workspace);
  const [draft, setDraft] = useState<DraftState>(EMPTY_DRAFT);
  const [dragActive, setDragActive] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const [uploadingImg, setUploadingImg] = useState(false);
  const [editing, setEditing] = useState<EditState | null>(null);
  const [policyOpen, setPolicyOpen] = useState(false);
  const [sweeping, setSweeping] = useState(false);
  const [triageTargets, setTriageTargets] = useState<InboxItem[] | null>(null);
  const [cardMenu, setCardMenu] = useState<{ item: InboxItem; x: number; y: number } | null>(null);
  const [lightbox, setLightbox] = useState<{ images: InboxImageAsset[]; index: number } | null>(null);
  const [batchMode, setBatchMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [focusedId, setFocusedId] = useState<string | null>(null);

  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const policyRef = useRef<HTMLDivElement | null>(null);
  const cardMenuRef = useRef<HTMLDivElement | null>(null);
  const lastSelectedIdRef = useRef<string | null>(null);
  const loadSeqRef = useRef(0);
  const cardRefs = useRef<Map<string, HTMLElement>>(new Map());

  const { items, activeCount, staleCount, policy } = stream;

  const loadInbox = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    const reqKey = `${apiBase}::${tab}::${tagFilter}`;
    try {
      const res = await api.listInbox({ state: tab, tag: tagFilter || undefined, limit: 200 });
      const next: InboxStream = { items: res.items || [], activeCount: res.active_count || 0, staleCount: res.stale_count || 0, policy: res.policy };
      warmInboxCache.set(reqKey, next);
      if (seq === loadSeqRef.current) {
        setStream(next);
        setIsSummaryHydrated(false);
      }
    } catch (err) {
      if (seq === loadSeqRef.current) {
        pushToast({ kind: 'error', message: `Failed to load Inbox: ${err instanceof Error ? err.message : String(err)}` });
      }
    } finally {
      if (seq === loadSeqRef.current) {
        setLoading(false);
      }
    }
  }, [api, apiBase, pushToast, tab, tagFilter]);

  const refreshAll = useCallback(() => Promise.all([loadInbox(), refreshWorkspace()]), [loadInbox, refreshWorkspace]);

  useEffect(() => {
    const cached = warmInboxCache.get(cacheKey);
    if (cached) {
      setStream((p) => ({ ...cached, policy: cached.policy ?? p.policy }));
      setIsSummaryHydrated(false);
      setLoading(false);
    } else if (workspace) {
      const seeded = hydrate();
      setStream((p) => ({ ...seeded, policy: p.policy }));
      setIsSummaryHydrated(true);
      setLoading(false);
    } else {
      setIsSummaryHydrated(true);
    }
    void loadInbox();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cacheKey, loadInbox, sseTick]);

  useEffect(() => {
    const visible = new Set(items.map((it) => it.id));
    setSelectedIds((prev) => { const n = new Set([...prev].filter((id) => visible.has(id))); return n.size === prev.size ? prev : n; });
    setFocusedId((prev) => (prev && visible.has(prev) ? prev : null));
  }, [items]);

  useEffect(() => {
    if (!policyOpen && !cardMenu && !lightbox) return;
    const onDown = (e: MouseEvent) => {
      if (policyOpen && policyRef.current && !policyRef.current.contains(e.target as Node)) setPolicyOpen(false);
      if (cardMenu && cardMenuRef.current && !cardMenuRef.current.contains(e.target as Node)) setCardMenu(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); if (lightbox) setLightbox(null); else if (cardMenu) setCardMenu(null); else setPolicyOpen(false); }
      else if (lightbox && lightbox.images.length > 1 && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) {
        e.preventDefault();
        setLightbox((p) => (p ? { ...p, index: (p.index + (e.key === 'ArrowRight' ? 1 : -1) + p.images.length) % p.images.length } : null));
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey, true); };
  }, [cardMenu, lightbox, policyOpen]);

  const timelineGroups = useMemo(() => groupInboxItemsByTimeline(items), [items]);
  const orderedItems = useMemo(() => timelineGroups.flatMap((g) => g.items), [timelineGroups]);
  const selectedItems = useMemo(() => orderedItems.filter((it) => selectedIds.has(it.id)), [orderedItems, selectedIds]);

  useEffect(() => { if (focusedId) cardRefs.current.get(focusedId)?.scrollIntoView?.({ block: 'nearest', behavior: 'smooth' }); }, [focusedId]);

  const resizeComposer = (el: HTMLTextAreaElement | null) => { if (el) { el.style.height = 'auto'; el.style.height = `${Math.min(260, Math.max(34, el.scrollHeight))}px`; } };

  const commitTagDraft = (override?: string) => {
    const clean = (override ?? draft.tagInput).replace(/^#/, '').trim();
    setDraft((d) => ({ ...d, tags: clean && !d.tags.includes(clean) ? [...d.tags, clean] : d.tags, tagInput: '', addingTag: false }));
  };

  const insertChecklistAtCursor = () => {
    const el = composerRef.current;
    if (!el) { setDraft((d) => ({ ...d, body: d.body ? `${d.body}\n- [ ] ` : '- [ ] ' })); return; }
    const start = el.selectionStart ?? draft.body.length, snip = start > 0 && draft.body[start - 1] !== '\n' ? '\n- [ ] ' : '- [ ] ';
    setDraft((d) => ({ ...d, body: d.body.slice(0, start) + snip + d.body.slice(el.selectionEnd ?? d.body.length) }));
    window.requestAnimationFrame(() => { el.focus(); el.setSelectionRange(start + snip.length, start + snip.length); resizeComposer(el); });
  };

  const uploadImages = async (files: File[]) => {
    const imgs = files.filter((f) => f.type.startsWith('image/'));
    if (!imgs.length) return;
    setUploadingImg(true);
    try {
      const added = await Promise.all(imgs.map(async (f) => ({ sha256: (await api.uploadBlob(f, f.name || 'inbox-image.png')).sha256, name: f.name || 'image' })));
      setDraft((d) => ({ ...d, images: [...d.images, ...added] }));
      pushToast({ kind: 'success', message: added.length === 1 ? 'Image attached' : `${added.length} images attached` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Image upload failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally { setUploadingImg(false); }
  };

  const openInlineEdit = useCallback(
    async (item: InboxItem) => {
      setCardMenu(null);
      if (isSummaryHydrated) {
        try {
          const detail = await api.getNote(item.id);
          const fullMd = detail.content_json
            ? (await api.stringifyMarkdown(detail.content_json)).markdown
            : detail.plain_text || '';
          setEditing({
            id: item.id,
            title: detail.title || '',
            body: fullMd.replace(/\r\n/g, '\n'),
            saving: false,
          });
        } catch (err) {
          pushToast({ kind: 'error', message: `Failed to load memo for editing: ${err instanceof Error ? err.message : String(err)}` });
        }
        return;
      }
      setEditing({
        id: item.id,
        title: item.title || '',
        body: (item.markdown || item.excerpt || '').replace(/\r\n/g, '\n'),
        saving: false,
      });
    },
    [api, isSummaryHydrated, pushToast],
  );

  const handleToggleTodo = async (item: InboxItem, lineIdx: number, checked: boolean) => {
    if (isSummaryHydrated) return;
    const lines = (item.markdown || item.excerpt || '').replace(/\r\n/g, '\n').trim().split('\n');
    if (lineIdx < 0 || lineIdx >= lines.length) return;
    lines[lineIdx] = lines[lineIdx].replace(/^(\s*[-*]\s+)\[[ xX]\](\s+)/, `$1[${checked ? 'x' : ' '}]$2`);
    const nextMd = lines.join('\n');
    clearWarmInboxCache();
    setStream((s) => ({ ...s, items: s.items.map((it) => (it.id === item.id ? { ...it, markdown: nextMd } : it)) }));
    try { await api.updateNote(item.id, { markdown: nextMd }); }
    catch (err) { pushToast({ kind: 'error', message: `Todo update failed: ${err instanceof Error ? err.message : String(err)}` }); await loadInbox(); }
  };

  const handleCapture = async () => {
    const title = draft.title.trim();
    const content = [draft.body.trim(), draft.images.map((i) => `![${i.name}](mote-blob://${i.sha256})`).join('\n')].filter(Boolean).join('\n\n');
    if ((!content && !title) || capturing) return;
    setCapturing(true);
    try {
      const pending = draft.tagInput.replace(/^#/, '').trim();
      const tags = pending && !draft.tags.includes(pending) ? [...draft.tags, pending] : draft.tags;
      await api.captureInbox({ title: title || undefined, content: content || title, tags, pinned: draft.pinned });
      clearWarmInboxCache();
      setDraft(EMPTY_DRAFT);
      if (composerRef.current) composerRef.current.style.height = '34px';
      if (tab === 'stale') setTab('active');
      await refreshAll();
    } catch (err) {
      pushToast({ kind: 'error', message: `Capture failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally { setCapturing(false); }
  };

  const saveEdit = async () => {
    if (!editing || editing.saving) return;
    setEditing((e) => (e ? { ...e, saving: true } : null));
    try {
      const nextTitle = editing.title.trim(), nextBody = editing.body;
      await api.updateNote(editing.id, { title: nextTitle, markdown: nextBody });
      clearWarmInboxCache();
      setStream((s) => ({ ...s, items: s.items.map((it) => (it.id === editing.id ? { ...it, title: nextTitle, markdown: nextBody, excerpt: nextBody } : it)) }));
      setEditing(null);
      await refreshAll();
    } catch (err) {
      setEditing((e) => (e ? { ...e, saving: false } : null));
      pushToast({ kind: 'error', message: `Save failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const patchPolicy = async (patch: Partial<InboxPolicy>) => {
    if (!policy) return;
    const prev = policy, next: InboxPolicy = { ...policy, ...patch, enabled: true };
    setStream((s) => ({ ...s, policy: next }));
    try { const saved = await api.updateInboxPolicy(next); clearWarmInboxCache(); setStream((s) => ({ ...s, policy: saved })); await loadInbox(); }
    catch (err) { setStream((s) => ({ ...s, policy: prev })); pushToast({ kind: 'error', message: `Failed to update policy: ${err instanceof Error ? err.message : String(err)}` }); }
  };

  const handleSweep = async () => {
    setSweeping(true);
    try {
      const res = await api.sweepInbox(false);
      clearWarmInboxCache();
      await refreshAll();
      const m = (res.transitioned_ids || []).length, t = (res.trashed_ids || []).length;
      pushToast({ kind: 'info', message: m === 0 && t === 0 ? 'Inbox sweep complete — no items due for transition' : `Sweep complete: ${m} moved to Stale, ${t} moved to Trash` });
    } catch (err) { pushToast({ kind: 'error', message: `Sweep failed: ${err instanceof Error ? err.message : String(err)}` }); }
    finally { setSweeping(false); }
  };

  // Unified mutation runner: handles card menu close, focus advancement, batch reset, refresh, ToastUndo, and error reporting.
  const runMutation = async (opts: {
    targets: InboxItem[]; run: () => Promise<unknown>; advanceFocus?: boolean; clearBatch?: boolean;
    toast?: { kind: 'success' | 'undo'; message: string; onUndo?: () => Promise<unknown> }; errorPrefix: string; rethrow?: boolean;
  }) => {
    setCardMenu(null);
    if (!opts.targets.length) return;
    try {
      await opts.run();
      clearWarmInboxCache();
      if (opts.advanceFocus) {
        const removed = new Set(opts.targets.map((t) => t.id));
        setFocusedId((prev) => {
          if (!prev || !removed.has(prev)) return prev;
          const idx = orderedItems.findIndex((it) => it.id === prev);
          return idx === -1 ? null : (orderedItems.slice(idx + 1).find((it) => !removed.has(it.id))?.id ?? [...orderedItems.slice(0, idx)].reverse().find((it) => !removed.has(it.id))?.id ?? null);
        });
      }
      if (opts.clearBatch) { setSelectedIds(new Set()); setBatchMode(false); }
      await refreshAll();
      if (opts.toast) {
        const { kind, message, onUndo } = opts.toast;
        pushToast(onUndo ? { kind, message, onUndo: async () => { await onUndo(); clearWarmInboxCache(); await refreshAll(); } } : { kind, message });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `${opts.errorPrefix}: ${err instanceof Error ? err.message : String(err)}` });
      if (opts.rethrow) throw err;
    }
  };

  const snoozeItem = (item: InboxItem) => {
    const d = policy?.stale_after_days || 7;
    return runMutation({ targets: [item], run: () => api.snoozeInboxItem(item.id, d), toast: { kind: 'success', message: `Kept active for ${d} more days` }, errorPrefix: 'Snooze failed' });
  };

  const toggleArchive = (targets: InboxItem[], toStale: boolean) => {
    const act = toStale ? 'archive' : 'restore_active', undo = toStale ? 'restore_active' : 'archive', n = targets.length;
    return runMutation({
      targets, advanceFocus: tab !== 'all', clearBatch: true,
      run: () => Promise.all(targets.map((it) => api.triageInboxItem(it.id, { action: act }))),
      toast: { kind: 'undo', message: n === 1 ? (toStale ? 'Archived memo to Stale' : 'Restored memo to Active') : (toStale ? `Archived ${n} memos to Stale` : `Restored ${n} memos to Active`), onUndo: () => Promise.all(targets.map((it) => api.triageInboxItem(it.id, { action: undo }))) },
      errorPrefix: 'Update failed',
    });
  };

  const toggleStar = (targets: InboxItem[], next?: boolean) =>
    runMutation({ targets, clearBatch: targets.length > 1, run: () => Promise.all(targets.map((it) => api.updateNote(it.id, { pinned: next ?? !targets.every((t) => t.pinned) }))), errorPrefix: 'Star update failed' });

  const promoteMemory = (targets: InboxItem[]) => {
    let createdMems: Array<{ id?: string }> = [];
    return runMutation({
      targets,
      advanceFocus: true,
      clearBatch: true,
      run: async () => {
        createdMems = await Promise.all(targets.map((it) => api.triageInboxItem(it.id, { action: 'promote_memory' })));
      },
      toast: {
        kind: 'undo',
        message: targets.length === 1 ? 'Promoted memo to Agent Memory' : `Promoted ${targets.length} memos to Agent Memory`,
        onUndo: () => {
          const origIds = new Set(targets.map((t) => t.id));
          const createdIds = createdMems
            .map((m) => m?.id)
            .filter((id): id is string => typeof id === 'string' && id.length > 0 && !origIds.has(id));
          return Promise.all([
            ...targets.map((it) => api.restoreNote(it.id)),
            ...createdIds.map((id) => api.deleteNote(id, true)),
          ]);
        },
      },
      errorPrefix: 'Promote failed',
    });
  };

  const trashItems = (targets: InboxItem[]) =>
    runMutation({ targets, advanceFocus: true, clearBatch: true, run: () => Promise.all(targets.map((it) => api.deleteNote(it.id, false))), toast: { kind: 'undo', message: targets.length === 1 ? 'Moved memo to Trash' : `Moved ${targets.length} memos to Trash`, onUndo: () => Promise.all(targets.map((it) => api.restoreNote(it.id))) }, errorPrefix: 'Delete failed' });

  const handleTriageSelect = async (dest: InboxTriageDestination) => {
    if (!triageTargets?.length) return;
    const targets = triageTargets, n = targets.length;
    setTriageTargets(null);
    if (dest.kind === 'memory') return promoteMemory(targets);
    if (dest.kind === 'collection') {
      const snaps = targets.map((it) => ({ id: it.id, prevTitle: it.title || '', derived: !it.title?.trim() ? deriveCollectionRecordTitle(it) : undefined }));
      return runMutation({
        targets, advanceFocus: true, clearBatch: true, rethrow: true,
        run: () => Promise.all(snaps.map((s) => api.triageInboxItem(s.id, { action: 'move', collection: dest.collectionId, title: s.derived }))),
        toast: { kind: 'undo', message: n === 1 ? `Added to ${dest.label}` : `Added ${n} memos to ${dest.label}`, onUndo: () => Promise.all(snaps.map((s) => api.updateNote(s.id, { folder_id: SYS_FOLDER_INBOX_ID, title: s.prevTitle }))) },
        errorPrefix: 'Move failed',
      });
    }
    return runMutation({
      targets, advanceFocus: true, clearBatch: true, rethrow: true,
      run: () => Promise.all(targets.map((it) => api.triageInboxItem(it.id, { action: 'move', folder: dest.kind === 'folder' ? dest.folderId : undefined }))),
      toast: { kind: 'undo', message: n === 1 ? `Filed to ${dest.label}` : `Filed ${n} memos to ${dest.label}`, onUndo: () => Promise.all(targets.map((it) => api.updateNote(it.id, { folder_id: SYS_FOLDER_INBOX_ID }))) },
      errorPrefix: 'Move failed',
    });
  };

  const toggleSelect = (id: string, shiftKey = false) => {
    setBatchMode(true);
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (shiftKey && lastSelectedIdRef.current) {
        const a = orderedItems.findIndex((it) => it.id === lastSelectedIdRef.current), b = orderedItems.findIndex((it) => it.id === id);
        if (a !== -1 && b !== -1) { for (let i = Math.min(a, b); i <= Math.max(a, b); i++) next.add(orderedItems[i].id); return next; }
      }
      if (next.has(id)) next.delete(id); else next.add(id);
      return next;
    });
    lastSelectedIdRef.current = id;
  };

  useEffect(() => {
    const stepFocus = (delta: 1 | -1, shiftKey: boolean) => {
      const curIdx = focusedId ? orderedItems.findIndex((it) => it.id === focusedId) : delta > 0 ? -1 : orderedItems.length;
      const nextItem = orderedItems[delta > 0 ? (curIdx < 0 ? 0 : Math.min(orderedItems.length - 1, curIdx + 1)) : Math.max(0, curIdx - 1)];
      setFocusedId(nextItem.id);
      if (!shiftKey) return;
      setBatchMode(true);
      setSelectedIds((prev) => { const n = new Set(prev); if (curIdx >= 0 && curIdx < orderedItems.length) n.add(orderedItems[curIdx].id); n.add(nextItem.id); return n; });
      lastSelectedIdRef.current = nextItem.id;
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isActivePane || e.defaultPrevented || commandPaletteOpen || shortcutsOpen || lintModalOpen || triageTargets || policyOpen || cardMenu || lightbox || editing) return;
      if (e.key === 'Escape') {
        if (draft.addingTag) setDraft((d) => ({ ...d, addingTag: false, tagInput: '' }));
        else if (batchMode || selectedIds.size) { e.preventDefault(); setBatchMode(false); setSelectedIds(new Set()); }
        else if (focusedId) { e.preventDefault(); setFocusedId(null); }
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey || isEditable(e.target)) return;
      if (e.target instanceof Element) {
        if (e.target.closest('aside, [data-sidebar-item], [role="dialog"], [cmdk-root], .ProseMirror')) return;
        if ((e.key === 'Enter' || e.key === ' ') && e.target.closest('button, a, [role="button"]')) return;
      }
      const key = e.key.toLowerCase();
      if (key === 'c') { e.preventDefault(); composerRef.current?.focus(); return; }
      if (TAB_KEYS[key]) { e.preventDefault(); setTab(TAB_KEYS[key]); return; }
      if (!orderedItems.length) return;
      if (key === 'j' || e.key === 'ArrowDown') { e.preventDefault(); stepFocus(1, e.shiftKey); return; }
      if (key === 'k' || e.key === 'ArrowUp') { e.preventDefault(); stepFocus(-1, e.shiftKey); return; }

      const active = focusedId ? orderedItems.find((it) => it.id === focusedId) ?? null : null;
      const batchOrActive = selectedItems.length ? selectedItems : active ? [active] : [];
      if (key === 'x' && active) { e.preventDefault(); toggleSelect(active.id, e.shiftKey); }
      else if (key === 'm' && batchOrActive.length) { e.preventDefault(); setTriageTargets(batchOrActive); }
      else if ((e.key === 'Backspace' || e.key === 'Delete') && batchOrActive.length) { e.preventDefault(); void trashItems(batchOrActive); }
      else if (!active) return;
      else if (e.key === 'Enter') { e.preventDefault(); navigate({ kind: 'note', noteId: active.id }); }
      else if (key === 'e') { e.preventDefault(); void openInlineEdit(active); }
      else if (key === 'a') { e.preventDefault(); void toggleArchive([active], active.inbox_state !== 'stale'); }
      else if (key === 's') { e.preventDefault(); void toggleStar([active]); }
      else if (key === 'f') { e.preventDefault(); void snoozeItem(active); }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [batchMode, cardMenu, commandPaletteOpen, draft.addingTag, editing, focusedId, isActivePane, lightbox, lintModalOpen, navigate, openInlineEdit, orderedItems, policyOpen, selectedIds, selectedItems, shortcutsOpen, triageTargets]);

  const handleWikiLink = (target: string) => {
    const q = target.trim().toLowerCase();
    const hit = q && (workspace?.notes || []).find((n) => !n.deleted_at && (n.id === target || (n.title || '').trim().toLowerCase() === q));
    if (hit) navigate({ kind: 'note', noteId: hit.id });
    else if (q) pushToast({ kind: 'info', message: `Note “${target}” not found in workspace` });
  };

  const allTagsInStream = useMemo(() => {
    const m = new Map<string, number>();
    for (const it of items) for (const t of it.tags || []) m.set(t, (m.get(t) || 0) + 1);
    return [...m.entries()].sort((a, b) => b[1] - a[1]).slice(0, 12);
  }, [items]);

  const tagSuggestions = useMemo(() => {
    const q = draft.tagInput.replace(/^#/, '').trim().toLowerCase(), seen = new Set(draft.tags);
    const pool = [...allTagsInStream.map(([t]) => t), ...(workspace?.tags || []).map((t) => (typeof t === 'string' ? t : t.label))]
      .filter((t): t is string => Boolean(t) && !seen.has(t) && (seen.add(t), true));
    return (q ? pool.filter((t) => t.toLowerCase().includes(q)) : pool).slice(0, 6);
  }, [allTagsInStream, draft.tagInput, draft.tags, workspace?.tags]);

  const canCapture = Boolean(draft.body.trim() || draft.title.trim() || draft.images.length);
  const quickNoteHk = typeof window !== 'undefined' && window.moteDesktop?.isElectron ? formatAcceleratorDisplay(desktopSettings.quicknote_hotkey) : '';
  const iconBtnCls = 'inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer';
  const pillBtnCls = 'inline-flex h-[28px] shrink-0 items-center gap-1 rounded-full px-2.5 max-sm:px-2 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer';
  const topBtnCls = (active: boolean) => `mote-glass-pill inline-flex h-[34px] items-center gap-1.5 rounded-full px-3 max-sm:w-[34px] max-sm:justify-center max-sm:px-0 text-[12px] font-medium transition-colors cursor-pointer ${active ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15'}`;

  const topbarLeft = (
    <div className="flex min-w-0 max-w-full items-center gap-2">
      <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] max-w-full min-w-0 shrink items-center gap-1.5 rounded-full px-[12px] text-[12.5px]">
        <button type="button" title="Back to Workspace Home" onClick={() => navigate({ kind: 'home' })} className="rounded-full px-1.5 py-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] max-md:hidden cursor-pointer">Workspace</button>
        <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)] max-md:hidden" />
        <Inbox className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
        <h1 className="m-0 text-[12.5px] font-semibold text-[var(--mote-fg)]">Inbox</h1>
      </div>
      {staleCount > 0 && tab !== 'stale' && (
        <button type="button" onClick={() => setTab('stale')} title="View stale memos" className="mote-glass-pill inline-flex h-[26px] items-center gap-1.5 rounded-full px-2.5 text-[11px] font-medium text-amber-600 hover:brightness-98 dark:text-amber-400 max-sm:hidden cursor-pointer">
          <span className="h-1.5 w-1.5 rounded-full bg-amber-500" />{staleCount} stale
        </button>
      )}
    </div>
  );

  const topbarRight = (
    <div className="flex items-center gap-[4px]">
      <SegmentedGlassPill ariaLabel="Inbox filter" value={tab} onChange={setTab} defaultButtonClass="px-3 max-sm:px-2 text-[12px] max-sm:text-[11.5px]" activeTextClass="font-medium text-[var(--mote-fg)]" inactiveTextClass="font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]" options={[{ id: 'active', testId: 'inbox-tab-active', label: `Active${activeCount > 0 ? ` (${activeCount})` : ''}` }, { id: 'stale', testId: 'inbox-tab-stale', label: `Stale${staleCount > 0 ? ` (${staleCount})` : ''}` }, { id: 'all', testId: 'inbox-tab-all', label: 'All' }]} />
      <button type="button" data-testid="inbox-batch-toggle" disabled={orderedItems.length === 0 && !batchMode} aria-label={batchMode ? 'Exit batch selection' : 'Batch select memos'} title={batchMode ? 'Exit selection (Esc)' : 'Select memos for batch triage'} onClick={() => { setBatchMode(!batchMode); if (batchMode) setSelectedIds(new Set()); }} className={`${topBtnCls(batchMode)} min-w-[76px] max-sm:min-w-[34px] justify-center disabled:opacity-40 disabled:pointer-events-none`}>
        <CheckSquare className="h-3.5 w-3.5" /><span className="max-sm:hidden">{batchMode ? 'Done' : 'Select'}</span>
      </button>
      <div ref={policyRef} className="relative">
        <button type="button" data-testid="inbox-policy-trigger" aria-label="Inbox policy" title="Configure Inbox auto-expiration policy" onClick={() => setPolicyOpen((v) => !v)} className={topBtnCls(policyOpen)}>
          <SlidersHorizontal className="h-3.5 w-3.5" /><span className="max-sm:hidden">Policy</span>
        </button>
        <InboxPolicyPopover open={policyOpen} policy={policy} sweeping={sweeping} onPatch={(p) => void patchPolicy(p)} onSweep={() => void handleSweep()} />
      </div>
    </div>
  );

  const batchActions = [
    { aria: 'Move selected', label: 'Move', icon: FolderInput, onClick: () => setTriageTargets(selectedItems), danger: false },
    { aria: tab === 'stale' ? 'Restore selected' : 'Archive selected', label: tab === 'stale' ? 'Restore' : 'Archive', icon: tab === 'stale' ? RotateCcw : Archive, onClick: () => void toggleArchive(selectedItems, tab !== 'stale'), danger: false },
    { aria: 'Star selected', label: 'Star', icon: Star, onClick: () => void toggleStar(selectedItems), danger: false },
    { aria: 'Trash selected', label: 'Trash', icon: Trash2, onClick: () => void trashItems(selectedItems), danger: true },
  ];

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden">
      {useGlobalTopbar ? <><TopbarLeft>{topbarLeft}</TopbarLeft><TopbarRight>{topbarRight}</TopbarRight></> : <div className="flex h-[52px] shrink-0 items-center justify-between border-b border-[var(--mote-border)] px-6 max-sm:px-3">{topbarLeft}{topbarRight}</div>}

      <div data-mote-scroll="primary" className={`flex-1 overflow-y-auto px-6 max-sm:px-3.5 pb-20 ${useGlobalTopbar ? 'pt-[74px]' : 'pt-6'}`} style={{ scrollbarGutter: 'stable' }}>
        <div className="mx-auto w-full max-w-[740px] space-y-4">
          {/* Compact-by-Default Rich Capture Composer */}
          <div
            onDragOver={(e) => { if (Array.from(e.dataTransfer.types || []).includes('Files')) { e.preventDefault(); setDragActive(true); } }}
            onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragActive(false); }}
            onDrop={(e) => { setDragActive(false); const files = Array.from(e.dataTransfer.files || []); if (files.some((f) => f.type.startsWith('image/'))) { e.preventDefault(); void uploadImages(files); } }}
            className={`mote-card mote-focus-card rounded-[20px] px-4 py-3 transition-colors ${dragActive ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)]/30' : ''}`}
          >
            <input
              type="text" data-testid="inbox-title-input" value={draft.title} placeholder="Title (optional)"
              onChange={(e) => setDraft((d) => ({ ...d, title: e.target.value }))}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) { e.preventDefault(); void handleCapture(); }
                else if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); composerRef.current?.focus(); }
                else if (e.key === 'Escape') e.currentTarget.blur();
              }}
              className="mb-1 w-full bg-transparent text-[14px] font-semibold leading-snug text-[var(--mote-fg)] placeholder:font-normal placeholder:text-[var(--mote-muted)]/50 outline-none"
            />
            <textarea
              ref={composerRef} rows={1} data-testid="inbox-composer" value={draft.body} placeholder="Capture a thought… (#tags)"
              onChange={(e) => { const v = e.target.value; setDraft((d) => ({ ...d, body: v })); resizeComposer(composerRef.current); }}
              onPaste={(e) => { const imgs = Array.from(e.clipboardData?.items || []).filter((i) => i.type.startsWith('image/')).map((i) => i.getAsFile()).filter((f): f is File => Boolean(f)); if (imgs.length) { e.preventDefault(); void uploadImages(imgs); } }}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) { e.preventDefault(); void handleCapture(); }
                else if (e.key === 'Escape') e.currentTarget.blur();
                else handleListEnter(e, draft.body, (v) => setDraft((d) => ({ ...d, body: v })), resizeComposer);
              }}
              className="min-h-[34px] w-full resize-none bg-transparent text-[14px] leading-[1.6] text-[var(--mote-fg)] placeholder:text-[var(--mote-muted)]/65 outline-none"
            />

            {draft.images.length > 0 && (
              <div data-testid="inbox-draft-images" className="mt-2 flex flex-wrap items-center gap-2">
                {draft.images.map((img, idx) => (
                  <div key={`${img.sha256}-${idx}`} className="group/thumb relative h-[56px] w-[56px] overflow-hidden rounded-[10px] border border-[var(--mote-border)] bg-[var(--mote-wash-subtle)]">
                    <img src={api.blobUrl(img.sha256)} alt={img.name} className="h-full w-full object-cover" />
                    <button type="button" aria-label={`Remove ${img.name}`} onClick={() => setDraft((d) => ({ ...d, images: d.images.filter((_, i) => i !== idx) }))} className="absolute top-1 right-1 inline-flex h-[18px] w-[18px] items-center justify-center rounded-full bg-black/65 text-white opacity-90 hover:bg-black cursor-pointer"><X className="h-2.5 w-2.5" /></button>
                  </div>
                ))}
              </div>
            )}

            <div className="mt-1.5 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--mote-border)]/60 pt-2">
              <div className="relative flex flex-wrap items-center gap-1.5">
                {draft.tags.map((t) => (
                  <span key={t} className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium ${tagColorClass(t)}`}>
                    #{t}<button type="button" title={`Remove #${t}`} onClick={() => setDraft((d) => ({ ...d, tags: d.tags.filter((x) => x !== t) }))} className="opacity-60 hover:opacity-100 cursor-pointer"><X className="h-2.5 w-2.5" /></button>
                  </span>
                ))}
                {draft.addingTag ? (
                  <div className="relative">
                    <input autoFocus value={draft.tagInput} onChange={(e) => setDraft((d) => ({ ...d, tagInput: e.target.value }))} onBlur={() => window.setTimeout(() => commitTagDraft(), 120)} onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ',') { e.preventDefault(); commitTagDraft(); } else if (e.key === 'Escape') setDraft((d) => ({ ...d, tagInput: '', addingTag: false })); }} placeholder="tag…" className="mote-field-pill mote-pop-in w-24 px-2.5 py-0.5 text-[11.5px]" />
                    {tagSuggestions.length > 0 && (
                      <div className="mote-glass-popover absolute left-0 top-full z-40 mt-1 flex min-w-[140px] flex-col rounded-[12px] p-1">
                        {tagSuggestions.map((t) => <button key={t} type="button" onMouseDown={(e) => { e.preventDefault(); commitTagDraft(t); }} className="flex items-center gap-1 rounded-[8px] px-2 py-1 text-left text-[11.5px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"><span className="opacity-55">#</span><span className="truncate">{t}</span></button>)}
                      </div>
                    )}
                  </div>
                ) : (
                  <button type="button" title="Add tag to memo" onClick={() => setDraft((d) => ({ ...d, addingTag: true }))} className="inline-flex h-[24px] items-center gap-1 rounded-full px-2 text-[11.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"><Hash className="h-3 w-3" /><span>Tag</span></button>
                )}
                <button type="button" title="Insert checklist item" aria-label="Insert checklist item" onClick={insertChecklistAtCursor} className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"><ListTodo className="h-3.5 w-3.5" /></button>
                <input ref={fileInputRef} type="file" accept="image/*" multiple className="hidden" onChange={(e) => { const f = Array.from(e.target.files || []); if (f.length) void uploadImages(f); e.target.value = ''; }} />
                <button type="button" disabled={uploadingImg} title={`Attach image (or paste with ${modKey('CmdOrCtrl+V')})`} aria-label="Attach image" onClick={() => fileInputRef.current?.click()} className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer disabled:opacity-45"><ImagePlus className="h-3.5 w-3.5" /></button>
                <button type="button" title={draft.pinned ? 'Starred (exempt from expiration)' : 'Star to exempt from expiration'} aria-label={draft.pinned ? 'Remove star' : 'Star memo'} onClick={() => setDraft((d) => ({ ...d, pinned: !d.pinned }))} className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-full transition-colors cursor-pointer ${draft.pinned ? 'bg-amber-500/15 text-amber-500' : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'}`}><Star className="h-3.5 w-3.5" fill={draft.pinned ? 'currentColor' : 'none'} /></button>
              </div>
              <button type="button" data-testid="inbox-capture-btn" title={`Capture memo (${modKey('CmdOrCtrl+↵')})`} disabled={!canCapture || capturing} onClick={() => void handleCapture()} className="inline-flex items-center gap-1.5 rounded-full bg-[var(--mote-accent)] px-3.5 py-1.5 text-[12px] font-medium text-white shadow-sm transition-opacity hover:opacity-92 disabled:opacity-40 cursor-pointer disabled:cursor-not-allowed">
                <Plus className="h-3.5 w-3.5" /><span>{capturing ? 'Saving…' : 'Capture'}</span><span className="ml-0.5 text-[10.5px] opacity-80 max-md:hidden">{modKey('CmdOrCtrl+↵')}</span>
              </button>
            </div>
          </div>

          {/* Tag Filter Strip */}
          {(allTagsInStream.length > 0 || tagFilter) && (
            <div className="flex flex-wrap items-center gap-1.5">
              {tagFilter && <button type="button" onClick={() => setTagFilter('')} className="inline-flex items-center gap-1 rounded-full bg-[var(--mote-accent)] px-2.5 py-0.5 text-[11.5px] font-medium text-white cursor-pointer">#{tagFilter}<X className="h-3 w-3" /></button>}
              {allTagsInStream.filter(([t]) => t !== tagFilter).map(([t, cnt]) => (
                <button key={t} type="button" onClick={() => setTagFilter(t)} className="inline-flex items-center gap-1 rounded-full border border-[var(--mote-border)] bg-[var(--mote-card)] px-2.5 py-0.5 text-[11.5px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer">#{t}<span className="opacity-60">{cnt}</span></button>
              ))}
            </div>
          )}

          {/* Day-Grouped Timeline Stream */}
          {loading ? (
            <div className="py-12 text-center text-[13px] text-[var(--mote-muted)]">Loading Inbox…</div>
          ) : orderedItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-16 text-center">
              <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-full bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]"><Inbox className="h-5 w-5" /></div>
              <div className="text-[14px] font-semibold text-[var(--mote-fg)]">{tagFilter ? `No memos tagged #${tagFilter}` : tab === 'stale' ? 'No Stale Memos' : 'Inbox Zero'}</div>
              <p className="mt-1 max-w-[360px] text-[12.5px] text-[var(--mote-muted)]">{tagFilter ? 'Clear the tag filter to view other memos in Inbox.' : tab === 'stale' ? 'Everything you captured has been filed or is still fresh.' : quickNoteHk ? `Capture quick thoughts above or press ${quickNoteHk} anywhere. File keepers into a Folder or Collection anytime.` : 'Capture quick thoughts above. File keepers into a Folder or Collection anytime.'}</p>
              <button type="button" onClick={() => (tagFilter ? setTagFilter('') : tab === 'stale' && activeCount > 0 ? setTab('active') : composerRef.current?.focus())} className="mote-glass-pill mt-4 rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer">
                {tagFilter ? 'Clear filter' : tab === 'stale' && activeCount > 0 ? `View Active (${activeCount})` : 'Write a memo'}
              </button>
            </div>
          ) : (
            <div key={`${tab}:${tagFilter}`} className="mote-view-in space-y-5">
              {timelineGroups.map((group) => (
                <section key={group.key} data-testid={`inbox-group-${group.key}`} className="space-y-2.5">
                  <div className="flex items-center gap-2 px-1">
                    {group.kind === 'starred' ? <Star className="h-3 w-3 shrink-0 text-amber-500" fill="currentColor" /> : <span className="h-[6px] w-[6px] shrink-0 rounded-full bg-[var(--mote-accent)]/65" />}
                    <h2 className="m-0 text-[12px] font-semibold tracking-tight text-[var(--mote-fg)]/85">{group.label}</h2>
                    {group.subtitle && <span className="text-[11px] text-[var(--mote-muted)]/80">{group.subtitle}</span>}
                    <span className="rounded-full bg-[var(--mote-wash-subtle)] px-1.5 py-[0.5px] text-[10.5px] tabular-nums text-[var(--mote-muted)]">{group.items.length}</span>
                    <div className="h-px flex-1 bg-[var(--mote-border)]/65" />
                  </div>
                  <div className="space-y-2.5 sm:border-l sm:border-[var(--mote-border)]/70 sm:pl-3.5">
                    {group.items.map((item) => {
                      const isStale = item.inbox_state === 'stale', badge = describeInboxLifecycle(item), isEditing = editing?.id === item.id;
                      const isSelected = selectedIds.has(item.id), isFocused = focusedId === item.id;
                      return (
                        <article
                          key={item.id}
                          ref={(el) => { if (el) cardRefs.current.set(item.id, el); else cardRefs.current.delete(item.id); }}
                          data-testid="inbox-card" data-focused={isFocused ? 'true' : undefined} data-selected={isSelected ? 'true' : undefined}
                          onMouseEnter={() => void prefetchNote(item.id)}
                          className={`mote-card mote-focus-card group rounded-[18px] px-4 py-3.5 transition-colors ${isSelected ? 'border-[var(--mote-accent)]/65 bg-[var(--mote-accent-soft)]/25' : isFocused ? 'ring-2 ring-[var(--mote-accent)]/50' : isStale && !isEditing ? 'border-amber-500/35 hover:border-amber-500/60 dark:border-amber-400/30 dark:hover:border-amber-400/55' : ''}`}
                        >
                          <div className="mb-1.5 flex min-h-[26px] items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-2 text-[11.5px] text-[var(--mote-muted)]">
                              <div onClick={(e) => { e.stopPropagation(); toggleSelect(item.id, e.shiftKey); }} className={`flex shrink-0 items-center transition-opacity ${batchMode || isSelected ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100 max-md:hidden'}`}>
                                <Checkbox checked={isSelected} onChange={() => {}} aria-label={`Select ${item.title || 'memo'}`} />
                              </div>
                              <span title={item.created_at ? new Date(item.created_at).toLocaleString() : undefined} className="whitespace-nowrap tabular-nums">{formatInboxCardTime(item.created_at || item.updated_at)}</span>
                              {item.pinned && <button type="button" title="Starred — exempt from auto-expiration (click to unstar)" aria-label="Unstar memo" onClick={(e) => { e.stopPropagation(); void toggleStar([item], false); }} className="inline-flex shrink-0 items-center text-amber-500 hover:opacity-80 cursor-pointer"><Star className="h-3 w-3" fill="currentColor" /></button>}
                              {badge && <span data-testid="inbox-lifecycle-badge" className={`inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-[1px] text-[10.5px] font-medium whitespace-nowrap ${badge.tone === 'stale' ? 'bg-amber-500/14 text-amber-700 dark:text-amber-300' : 'bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]'}`}>{badge.tone === 'stale' && <Archive className="h-2.5 w-2.5" />}<span>{badge.label}</span></span>}
                            </div>

                            {isEditing ? (
                              <div className="mote-fade-in flex shrink-0 items-center gap-1">
                                <button type="button" title="Open in full editor" aria-label="Open in full editor" onClick={() => navigate({ kind: 'note', noteId: item.id })} className={iconBtnCls}><ExternalLink className="h-3.5 w-3.5" /></button>
                                <button type="button" title="Cancel editing (Esc)" onClick={() => setEditing(null)} className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">Cancel</button>
                                <button type="button" data-testid="inbox-inline-save" title={`Save changes (${modKey('CmdOrCtrl+↵')})`} disabled={editing.saving} onClick={() => void saveEdit()} className="inline-flex h-[24px] items-center gap-1 rounded-full bg-[var(--mote-accent)] px-2.5 text-[11.5px] font-medium text-white hover:opacity-92 disabled:opacity-50 cursor-pointer">
                                  <span>{editing.saving ? 'Saving…' : 'Save'}</span><span className="text-[10px] opacity-80 max-md:hidden">{modKey('CmdOrCtrl+↵')}</span>
                                </button>
                              </div>
                            ) : (
                              <div className={`flex shrink-0 items-center gap-0.5 transition-opacity duration-[var(--mote-dur-hover)] ${isFocused || cardMenu?.item.id === item.id ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100 max-md:opacity-100'}`}>
                                <button type="button" aria-label="Move" data-testid="inbox-move-btn" title="File to Folder, Collection, or Memory (M)" onClick={(e) => { e.stopPropagation(); setTriageTargets([item]); }} className="inline-flex h-[24px] items-center gap-1 rounded-[7px] px-2 max-sm:w-[26px] max-sm:justify-center max-sm:px-0 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"><FolderInput className="h-3.5 w-3.5" /><span className="max-sm:hidden">Move</span></button>
                                <button type="button" title="Edit title and content inline (E)" aria-label="Edit memo" onClick={(e) => { e.stopPropagation(); void openInlineEdit(item); }} className={iconBtnCls}><Pencil className="h-3.5 w-3.5" /></button>
                                {isStale ? (
                                  <button type="button" title="Restore to Active (A)" aria-label="Restore to Active" onClick={(e) => { e.stopPropagation(); void toggleArchive([item], false); }} className="inline-flex h-[24px] items-center gap-1 rounded-[7px] px-2 max-sm:hidden text-[11.5px] font-medium text-amber-600 hover:bg-amber-500/12 dark:text-amber-400 cursor-pointer"><RotateCcw className="h-3 w-3" /><span>Keep</span></button>
                                ) : (
                                  <button type="button" title={item.pinned ? 'Unstar (S)' : 'Star — exempt from expiration (S)'} aria-label={item.pinned ? 'Unstar' : 'Star (exempt from expiration)'} onClick={(e) => { e.stopPropagation(); void toggleStar([item]); }} className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] hover:bg-[var(--mote-wash-hover)] max-sm:hidden cursor-pointer ${item.pinned ? 'text-amber-500' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'}`}><Star key={item.pinned ? 's' : 'u'} className={`h-3.5 w-3.5 ${item.pinned ? 'mote-icon-pop' : ''}`} fill={item.pinned ? 'currentColor' : 'none'} /></button>
                                )}
                                <button type="button" title="Move to Trash (⌫)" aria-label="Move to Trash" onClick={(e) => { e.stopPropagation(); void trashItems([item]); }} className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-rose-500/12 hover:text-rose-500 max-sm:hidden cursor-pointer"><Trash2 className="h-3.5 w-3.5" /></button>
                                <button type="button" title="More actions" aria-label="More actions" onClick={(e) => { e.stopPropagation(); const r = e.currentTarget.getBoundingClientRect(); setCardMenu((p) => (p?.item.id === item.id ? null : { item, x: r.right - 208, y: r.bottom + 6 })); }} className={iconBtnCls}><MoreHorizontal className="h-3.5 w-3.5" /></button>
                              </div>
                            )}
                          </div>

                          {isEditing ? (
                            <div className="mote-fade-in space-y-1.5" onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setEditing(null); } else if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) { e.preventDefault(); void saveEdit(); } }}>
                              <input type="text" autoFocus data-testid="inbox-inline-title" value={editing.title} onChange={(e) => setEditing((ed) => (ed ? { ...ed, title: e.target.value } : null))} onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.metaKey && !e.ctrlKey) { e.preventDefault(); e.currentTarget.parentElement?.querySelector('textarea')?.focus(); } }} placeholder="Title (optional)" className="w-full bg-transparent text-[14px] font-semibold leading-snug text-[var(--mote-fg)] placeholder:font-normal placeholder:text-[var(--mote-muted)]/55 outline-none" />
                              <textarea data-testid="inbox-inline-body" rows={Math.max(2, Math.min(12, editing.body.split('\n').length))} value={editing.body} onChange={(e) => setEditing((ed) => (ed ? { ...ed, body: e.target.value } : null))} onKeyDown={(e) => handleListEnter(e, editing.body, (v) => setEditing((ed) => (ed ? { ...ed, body: v } : null)))} placeholder="Write your memo…" className="w-full resize-none bg-transparent text-[13.5px] leading-[1.6] text-[var(--mote-fg)]/92 placeholder:text-[var(--mote-muted)]/55 outline-none" />
                            </div>
                          ) : (
                            <div onClick={(e) => (batchMode ? toggleSelect(item.id, e.shiftKey) : navigate({ kind: 'note', noteId: item.id }))} className="cursor-pointer space-y-1.5">
                              {item.title && <div className="text-[14.5px] font-semibold leading-snug text-[var(--mote-fg)]">{item.title}</div>}
                              <InboxMarkdown markdown={item.markdown || item.excerpt || ''} blobUrl={(sha) => api.blobUrl(sha)} onToggleTodo={(lineIdx, nextChecked) => void handleToggleTodo(item, lineIdx, nextChecked)} onTagClick={setTagFilter} onWikiLinkClick={handleWikiLink} onImageClick={(images, index) => setLightbox({ images, index })} />
                            </div>
                          )}

                          {item.tags && item.tags.length > 0 && (
                            <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
                              {item.tags.map((t) => <button key={t} type="button" onClick={(e) => { e.stopPropagation(); setTagFilter(t); }} className={`rounded-full px-2 py-0.5 text-[11px] font-medium cursor-pointer ${tagColorClass(t)}`}>#{t}</button>)}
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

      {cardMenu && (
        <InboxCardMenu
          menuRef={cardMenuRef} item={cardMenu.item} x={cardMenu.x} y={cardMenu.y}
          selected={selectedIds.has(cardMenu.item.id)} snoozeDays={policy?.stale_after_days || 7}
          onAction={(a) => {
            const it = cardMenu.item;
            if (a === 'open') { setCardMenu(null); navigate({ kind: 'note', noteId: it.id }); }
            else if (a === 'select') { setCardMenu(null); toggleSelect(it.id, false); }
            else if (a === 'archive') void toggleArchive([it], it.inbox_state !== 'stale');
            else if (a === 'snooze') void snoozeItem(it);
            else if (a === 'memory') void promoteMemory([it]);
            else if (a === 'star') void toggleStar([it]);
            else void trashItems([it]);
          }}
        />
      )}

      {createPortal(
        <AnimatedOverlay
          open={batchMode}
          variant="pop-up"
          testId="inbox-batch-bar"
          className="mote-glass-popover fixed bottom-[20px] left-1/2 z-[60] flex max-w-[calc(100vw-20px)] -translate-x-1/2 items-center gap-2 overflow-x-auto rounded-full px-3.5 py-1.5 text-[12.5px] whitespace-nowrap max-sm:gap-1 max-sm:px-2.5 max-sm:text-[11.5px]"
        >
          <span className="shrink-0 font-semibold tabular-nums text-[var(--mote-fg)]">{selectedIds.size}<span className="max-sm:hidden"> selected</span></span>
          <div className="h-3.5 w-px shrink-0 bg-[var(--mote-border)]" />
          {batchActions.map(({ aria, label, icon: Icon, onClick, danger }) => (
            <button key={aria} type="button" aria-label={aria} disabled={!selectedItems.length} onClick={onClick} className={danger ? 'inline-flex h-[28px] shrink-0 items-center gap-1 rounded-full px-2.5 max-sm:px-2 font-medium text-[var(--mote-danger)] hover:bg-red-500/12 disabled:opacity-35 cursor-pointer' : pillBtnCls}>
              <Icon className="h-3.5 w-3.5" /><span className="max-sm:hidden">{label}</span>
            </button>
          ))}
          <div className="h-3.5 w-px shrink-0 bg-[var(--mote-border)]" />
          <button type="button" onClick={() => setSelectedIds(new Set(orderedItems.map((it) => it.id)))} className="inline-flex h-[28px] shrink-0 items-center rounded-full px-2 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"><span className="max-sm:hidden">Select </span>All</button>
          <button type="button" onClick={() => { setSelectedIds(new Set()); setBatchMode(false); }} className="inline-flex h-[28px] shrink-0 items-center rounded-full border border-[var(--mote-border-strong)] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer">Cancel</button>
        </AnimatedOverlay>,
        document.body,
      )}

      {triageTargets && triageTargets.length > 0 && (
        <InboxTriageModal title={triageTargets.length === 1 ? `File “${triageTargets[0].title || 'Memo'}”` : `File ${triageTargets.length} memos`} onClose={() => setTriageTargets(null)} onSelect={handleTriageSelect} />
      )}

      {lightbox && (
        <InboxLightbox images={lightbox.images} index={lightbox.index} onStep={(d) => setLightbox((p) => (p ? { ...p, index: (p.index + d + p.images.length) % p.images.length } : null))} onClose={() => setLightbox(null)} />
      )}
    </div>
  );
}

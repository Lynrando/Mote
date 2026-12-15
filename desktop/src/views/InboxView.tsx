import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Archive,
  Brain,
  ChevronRight,
  Clock,
  ExternalLink,
  FolderInput,
  Hash,
  ImagePlus,
  Inbox,
  Plus,
  RefreshCw,
  SlidersHorizontal,
  Star,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { PillSwitch } from '../components/PillSwitch';
import { Checkbox } from '../components/Checkbox';
import { MoveToFolderModal } from '../components/MoveToFolderModal';
import { formatRelativeTime, modKey, tagColorClass } from '../utils/format';
import type { InboxItem, InboxPolicy } from '../types/mote';
import { SYS_FOLDER_INBOX_ID } from '../types/mote';

type InboxFilterTab = 'active' | 'stale' | 'all';

const STAGE1_PRESETS = [
  { label: '3d', value: 3 },
  { label: '7d', value: 7 },
  { label: '14d', value: 14 },
  { label: '30d', value: 30 },
  { label: 'Off', value: 0 },
];

const STAGE2_PRESETS = [
  { label: '14d', value: 14 },
  { label: '30d', value: 30 },
  { label: '60d', value: 60 },
  { label: '90d', value: 90 },
  { label: 'Off', value: 0 },
];

export default function InboxView({ useGlobalTopbar = false }: { useGlobalTopbar?: boolean }) {
  const { api, sseTick, navigate, refreshWorkspace, pushToast, prefetchNote } = useWorkspace();

  const [tab, setTab] = useState<InboxFilterTab>('active');
  const [tagFilter, setTagFilter] = useState<string>('');
  const [items, setItems] = useState<InboxItem[]>([]);
  const [activeCount, setActiveCount] = useState(0);
  const [staleCount, setStaleCount] = useState(0);
  const [policy, setPolicy] = useState<InboxPolicy | null>(null);
  const [loading, setLoading] = useState(true);

  // Inline Memos composer state
  const [draft, setDraft] = useState('');
  const [draftTags, setDraftTags] = useState<string[]>([]);
  const [draftTagInput, setDraftTagInput] = useState('');
  const [addingTag, setAddingTag] = useState(false);
  const [draftPinned, setDraftPinned] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const [uploadingImg, setUploadingImg] = useState(false);
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  // Policy popover & Move modal state
  const [policyOpen, setPolicyOpen] = useState(false);
  const [sweeping, setSweeping] = useState(false);
  const [moveTarget, setMoveTarget] = useState<InboxItem | null>(null);
  const policyRef = useRef<HTMLDivElement | null>(null);

  const loadInbox = useCallback(async () => {
    try {
      const res = await api.listInbox({ state: tab, tag: tagFilter || undefined, limit: 200 });
      setItems(res.items || []);
      setActiveCount(res.active_count || 0);
      setStaleCount(res.stale_count || 0);
      setPolicy(res.policy);
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to load Inbox: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setLoading(false);
    }
  }, [api, pushToast, tab, tagFilter]);

  useEffect(() => {
    void loadInbox();
  }, [loadInbox, sseTick]);

  // Close policy popover on outside click / Escape
  useEffect(() => {
    if (!policyOpen) return;
    const onDown = (e: MouseEvent) => {
      if (policyRef.current && !policyRef.current.contains(e.target as Node)) {
        setPolicyOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setPolicyOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [policyOpen]);

  // Auto-grow composer textarea smoothly
  const handleDraftChange = (val: string) => {
    setDraft(val);
    const el = composerRef.current;
    if (el) {
      el.style.height = 'auto';
      el.style.height = `${Math.min(240, Math.max(68, el.scrollHeight))}px`;
    }
  };

  const commitTagDraft = () => {
    const clean = draftTagInput.replace(/^#/, '').trim();
    if (clean && !draftTags.includes(clean)) {
      setDraftTags((prev) => [...prev, clean]);
    }
    setDraftTagInput('');
    setAddingTag(false);
  };

  const uploadInboxImage = async (file: File) => {
    setUploadingImg(true);
    try {
      const uploaded = await api.uploadBlob(file, file.name || 'inbox-image.png');
      const snippet = `![${file.name || 'image'}](mote-blob://${uploaded.sha256})`;
      setDraft((prev) => (prev.trim() ? `${prev.trimEnd()}\n${snippet}` : snippet));
      pushToast({ kind: 'success', message: 'Image attached to memo' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Image upload failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setUploadingImg(false);
    }
  };

  const handleToggleTodoLine = async (item: InboxItem, lineIdx: number, nextChecked: boolean) => {
    const raw = (item.markdown || item.excerpt || '').replace(/\r\n/g, '\n');
    const lines = raw.split('\n');
    if (lineIdx < 0 || lineIdx >= lines.length) return;
    lines[lineIdx] = lines[lineIdx].replace(/^- \[[ xX]\] /, nextChecked ? '- [x] ' : '- [ ] ');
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
    const content = draft.trim();
    if (!content || capturing) return;
    setCapturing(true);
    try {
      const pendingTag = draftTagInput.replace(/^#/, '').trim();
      const tags = pendingTag && !draftTags.includes(pendingTag) ? [...draftTags, pendingTag] : draftTags;
      await api.captureInbox({ content, tags, pinned: draftPinned });
      setDraft('');
      setDraftTags([]);
      setDraftTagInput('');
      setDraftPinned(false);
      if (composerRef.current) composerRef.current.style.height = '68px';
      if (tab === 'stale') setTab('active');
      await Promise.all([loadInbox(), refreshWorkspace()]);
    } catch (err) {
      pushToast({ kind: 'error', message: `Capture failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setCapturing(false);
    }
  };

  const patchPolicy = async (patch: Partial<InboxPolicy>) => {
    if (!policy) return;
    const next: InboxPolicy = { ...policy, ...patch };
    setPolicy(next);
    try {
      const saved = await api.updateInboxPolicy(next);
      setPolicy(saved);
      await loadInbox();
    } catch (err) {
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

  const handleSnooze = async (item: InboxItem) => {
    try {
      const days = policy?.stale_after_days || 7;
      await api.snoozeInboxItem(item.id, days);
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({ kind: 'success', message: `Kept active for ${days} more days` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Snooze failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleToggleStar = async (item: InboxItem) => {
    try {
      await api.updateNote(item.id, { pinned: !item.pinned });
      await Promise.all([loadInbox(), refreshWorkspace()]);
    } catch (err) {
      pushToast({ kind: 'error', message: `Star update failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handlePromoteMemory = async (item: InboxItem) => {
    try {
      await api.triageInboxItem(item.id, { action: 'promote_memory' });
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({
        kind: 'success',
        message: 'Promoted memo to Agent Memory',
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Promote failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleTrash = async (item: InboxItem) => {
    try {
      await api.deleteNote(item.id, false);
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({
        kind: 'undo',
        message: 'Moved memo to Trash',
        onUndo: async () => {
          await api.restoreNote(item.id);
          await Promise.all([loadInbox(), refreshWorkspace()]);
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleMoveToFolder = async (folderId: string | null) => {
    if (!moveTarget) return;
    const item = moveTarget;
    setMoveTarget(null);
    try {
      if (folderId === SYS_FOLDER_INBOX_ID) return;
      await api.updateNote(item.id, { folder_id: folderId });
      await Promise.all([loadInbox(), refreshWorkspace()]);
      pushToast({
        kind: 'success',
        message: 'Filed note out of Inbox — auto-expiration cleared',
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Move failed: ${err instanceof Error ? err.message : String(err)}` });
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

  const topbarLeftNode = (
    <div className="flex items-center gap-2">
      <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full px-[12px] text-[12.5px]">
        <button
          type="button"
          onClick={() => navigate({ kind: 'home' })}
          className="rounded-full px-1.5 py-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          Workspace
        </button>
        <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
        <Inbox className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
        <h1 className="m-0 text-[12.5px] font-semibold text-[var(--mote-fg)]">Inbox</h1>
      </div>
      {staleCount > 0 && (
        <span className="mote-glass-pill inline-flex h-[26px] items-center gap-1.5 rounded-full px-2.5 text-[11px] font-medium text-amber-600 dark:text-amber-400">
          <span className="h-1.5 w-1.5 rounded-full bg-amber-500" />
          {staleCount} stale
        </span>
      )}
    </div>
  );

  const topbarRightNode = (
    <div className="flex items-center gap-[4px]">
      {/* Segmented filter pill */}
      <div className="mote-glass-pill inline-flex h-[34px] items-center gap-[2px] rounded-full p-[2.1px] text-[12px]">
        {(
          [
            { id: 'active', label: `Active${activeCount > 0 ? ` (${activeCount})` : ''}` },
            { id: 'stale', label: `Stale${staleCount > 0 ? ` (${staleCount})` : ''}` },
            { id: 'all', label: 'All' },
          ] as const
        ).map((seg) => (
          <button
            key={seg.id}
            type="button"
            data-testid={`inbox-tab-${seg.id}`}
            onClick={() => setTab(seg.id)}
            className={`h-full rounded-full px-3 font-medium transition-colors cursor-pointer ${
              tab === seg.id
                ? 'mote-glass-bubble text-[var(--mote-fg)]'
                : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
            }`}
          >
            {seg.label}
          </button>
        ))}
      </div>

      {/* Policy Popover Trigger */}
      <div ref={policyRef} className="relative">
        <button
          type="button"
          data-testid="inbox-policy-trigger"
          onClick={() => setPolicyOpen((v) => !v)}
          className={`mote-glass-pill inline-flex h-[34px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium transition-colors cursor-pointer ${
            policyOpen ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15'
          }`}
        >
          <SlidersHorizontal className="h-3.5 w-3.5" />
          <span>Policy</span>
        </button>

        {policyOpen && policy && (
          <div
            data-testid="inbox-policy-popover"
            className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-2 w-[340px] rounded-[18px] p-4"
          >
            <div className="mb-3 flex items-center justify-between">
              <span className="text-[13px] font-semibold text-[var(--mote-fg)]">Inbox Lifecycle</span>
              <PillSwitch
                checked={policy.enabled}
                ariaLabel="Enable Inbox auto-lifecycle"
                onChange={(enabled) => void patchPolicy({ enabled })}
              />
            </div>

            {/* Visual 3-Step Timeline Diagram (Principle 1: visual over prose) */}
            <div className="mb-4 flex items-center justify-between gap-1.5 rounded-[12px] border border-[var(--mote-border)] bg-[var(--mote-surface)] px-3 py-2.5 text-[11px]">
              <div className="flex flex-col items-center">
                <span className="rounded-full bg-[var(--mote-accent-soft)] px-2 py-0.5 font-semibold text-[var(--mote-accent)]">
                  Active
                </span>
              </div>
              <div className="flex flex-1 flex-col items-center text-[10px] text-[var(--mote-muted)]">
                <span>{policy.enabled && policy.stale_after_days > 0 ? `${policy.stale_after_days}d →` : 'manual'}</span>
                <div className="mt-0.5 h-[1px] w-full bg-[var(--mote-border)]" />
              </div>
              <div className="flex flex-col items-center">
                <span className="rounded-full bg-amber-500/14 px-2 py-0.5 font-semibold text-amber-600 dark:text-amber-400">
                  Stale
                </span>
              </div>
              <div className="flex flex-1 flex-col items-center text-[10px] text-[var(--mote-muted)]">
                <span>
                  {policy.enabled && policy.auto_delete_after_days > 0 ? `${policy.auto_delete_after_days}d →` : 'keep'}
                </span>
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
                <div className="flex items-center gap-1">
                  {STAGE1_PRESETS.map((p) => (
                    <button
                      key={p.label}
                      type="button"
                      onClick={() => void patchPolicy({ stale_after_days: p.value })}
                      className={`flex-1 rounded-[8px] py-1 text-[11.5px] font-medium transition-colors cursor-pointer ${
                        policy.stale_after_days === p.value
                          ? 'bg-[var(--mote-accent)] text-white'
                          : 'bg-[var(--mote-wash-hover)] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)]'
                      }`}
                    >
                      {p.label}
                    </button>
                  ))}
                </div>
              </div>

              <div>
                <div className="mb-1.5 flex items-center justify-between text-[var(--mote-muted)]">
                  <span>Move Stale → Trash after</span>
                </div>
                <div className="flex items-center gap-1">
                  {STAGE2_PRESETS.map((p) => (
                    <button
                      key={p.label}
                      type="button"
                      onClick={() => void patchPolicy({ auto_delete_after_days: p.value })}
                      className={`flex-1 rounded-[8px] py-1 text-[11.5px] font-medium transition-colors cursor-pointer ${
                        policy.auto_delete_after_days === p.value
                          ? 'bg-[var(--mote-accent)] text-white'
                          : 'bg-[var(--mote-wash-hover)] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)]'
                      }`}
                    >
                      {p.label}
                    </button>
                  ))}
                </div>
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
                  onClick={() => void handleRunSweep()}
                  className="inline-flex items-center gap-1 rounded-[8px] bg-[var(--mote-wash-hover)] px-2.5 py-1 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)] cursor-pointer disabled:opacity-50"
                >
                  <RefreshCw className={`h-3 w-3 ${sweeping ? 'animate-spin' : ''}`} />
                  <span>Sweep now</span>
                </button>
              </div>
            </div>
          </div>
        )}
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
        <div className="flex h-[52px] shrink-0 items-center justify-between border-b border-[var(--mote-border)] px-6">
          {topbarLeftNode}
          {topbarRightNode}
        </div>
      )}

      <div
        data-mote-scroll="primary"
        className={`flex-1 overflow-y-auto px-6 pb-16 ${useGlobalTopbar ? 'pt-[74px]' : 'pt-6'}`}
      >
        <div className="mx-auto w-full max-w-[740px] space-y-4">
          {/* Memos-style Inline Frosted Capture Composer */}
          <div className="rounded-[18px] border border-[var(--mote-border)] bg-[var(--mote-card)] p-3.5 shadow-[0_2px_12px_rgba(0,0,0,0.04)] transition-shadow focus-within:border-[var(--mote-accent)]/60 focus-within:shadow-[0_4px_20px_rgba(0,122,255,0.08)]">
            <textarea
              ref={composerRef}
              data-testid="inbox-composer"
              value={draft}
              onChange={(e) => handleDraftChange(e.target.value)}
              onPaste={(e) => {
                const items = Array.from(e.clipboardData?.items || []);
                const img = items.find((i) => i.type.startsWith('image/'))?.getAsFile();
                if (img) {
                  e.preventDefault();
                  void uploadInboxImage(img);
                }
              }}
              onKeyDown={(e) => {
                if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                  e.preventDefault();
                  void handleCapture();
                }
              }}
              placeholder="Write a quick thought… (#tags supported, filed notes never expire)"
              className="min-h-[68px] w-full resize-none bg-transparent text-[14px] leading-[1.6] text-[var(--mote-fg)] placeholder:text-[var(--mote-muted)]/70 outline-none"
            />
            <div className="mt-2 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--mote-border)]/70 pt-2.5">
              <div className="flex flex-wrap items-center gap-1.5">
                {draftTags.map((t) => (
                  <span
                    key={t}
                    className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium ${tagColorClass(t)}`}
                  >
                    #{t}
                    <button
                      type="button"
                      onClick={() => setDraftTags((prev) => prev.filter((x) => x !== t))}
                      className="opacity-60 hover:opacity-100 cursor-pointer"
                    >
                      <X className="h-2.5 w-2.5" />
                    </button>
                  </span>
                ))}
                {addingTag ? (
                  <input
                    autoFocus
                    value={draftTagInput}
                    onChange={(e) => setDraftTagInput(e.target.value)}
                    onBlur={commitTagDraft}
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
                    className="w-24 rounded-full border border-[var(--mote-accent)] bg-transparent px-2 py-0.5 text-[11.5px] text-[var(--mote-fg)] outline-none"
                  />
                ) : (
                  <button
                    type="button"
                    onClick={() => setAddingTag(true)}
                    className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <Hash className="h-3 w-3" />
                    <span>Tag</span>
                  </button>
                )}
                <input
                  ref={fileInputRef}
                  type="file"
                  accept="image/*"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) void uploadInboxImage(f);
                    e.target.value = '';
                  }}
                />
                <button
                  type="button"
                  disabled={uploadingImg}
                  title="Attach image (or paste with ⌘V)"
                  onClick={() => fileInputRef.current?.click()}
                  className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer disabled:opacity-45"
                >
                  <ImagePlus className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  title={draftPinned ? 'Starred (exempt from expiration)' : 'Star to exempt from expiration'}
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
                disabled={!draft.trim() || capturing}
                onClick={() => void handleCapture()}
                className="inline-flex items-center gap-1.5 rounded-full bg-[var(--mote-accent)] px-3.5 py-1.5 text-[12px] font-medium text-white shadow-sm transition-opacity hover:opacity-92 disabled:opacity-40 cursor-pointer disabled:cursor-not-allowed"
              >
                <Plus className="h-3.5 w-3.5" />
                <span>{capturing ? 'Saving…' : 'Capture'}</span>
                <span className="ml-0.5 text-[10.5px] opacity-80">{modKey('CmdOrCtrl+↵')}</span>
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

          {/* Chronological Memos Stream */}
          {loading ? (
            <div className="py-12 text-center text-[13px] text-[var(--mote-muted)]">Loading Inbox…</div>
          ) : items.length === 0 ? (
            <div className="flex flex-col items-center justify-center rounded-[20px] border border-dashed border-[var(--mote-border)] py-16 text-center">
              <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-full bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]">
                <Inbox className="h-5 w-5" />
              </div>
              <div className="text-[14px] font-semibold text-[var(--mote-fg)]">
                {tab === 'stale' ? 'No Stale Memos' : 'Inbox Zero'}
              </div>
              <p className="mt-1 max-w-[320px] text-[12.5px] text-[var(--mote-muted)]">
                {tab === 'stale'
                  ? 'Everything you captured has been filed or is still fresh.'
                  : 'Capture quick thoughts above or press Option+Space anywhere. Move keepers to a folder to archive permanently.'}
              </p>
            </div>
          ) : (
            <div className="space-y-2.5">
              {items.map((item) => {
                const isStale = item.inbox_state === 'stale';
                const countdownLabel = item.exempt
                  ? 'Exempt'
                  : isStale
                    ? item.days_until_trash !== undefined
                      ? `Trash in ${item.days_until_trash}d`
                      : 'Stale'
                    : item.days_until_stale !== undefined
                      ? `Stale in ${item.days_until_stale}d`
                      : null;

                return (
                  <article
                    key={item.id}
                    data-testid="inbox-card"
                    onMouseEnter={() => void prefetchNote(item.id)}
                    className={`group rounded-[16px] border bg-[var(--mote-card)] px-4 py-3.5 transition-colors ${
                      isStale
                        ? 'border-amber-500/40 hover:border-amber-500/65 dark:border-amber-400/35 dark:hover:border-amber-400/55'
                        : 'border-[var(--mote-border)] hover:border-[var(--mote-fg)]/18'
                    }`}
                  >
                    {/* Card Header: timestamp + stage badge + 0pt-jitter hover action rail */}
                    <div className="mb-1.5 flex h-[24px] items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-2 text-[11.5px] text-[var(--mote-muted)]">
                        <span>{formatRelativeTime(item.updated_at || item.created_at)}</span>
                        {countdownLabel && (
                          <span
                            className={`inline-flex items-center gap-1 rounded-full px-2 py-[1px] text-[10.5px] font-medium ${
                              item.exempt
                                ? 'bg-amber-500/12 text-amber-600 dark:text-amber-400'
                                : isStale
                                  ? 'bg-amber-500/16 text-amber-700 dark:text-amber-300'
                                  : 'bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]'
                            }`}
                          >
                            {item.exempt && <Star className="h-2.5 w-2.5" fill="currentColor" />}
                            {isStale && !item.exempt && <Archive className="h-2.5 w-2.5" />}
                            <span>{countdownLabel}</span>
                          </span>
                        )}
                      </div>

                      {/* Fixed-height 0pt-jitter hover action rail */}
                      <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100">
                        <button
                          type="button"
                          title="Move to Folder (clears expiry)"
                          onClick={() => setMoveTarget(item)}
                          className="inline-flex h-[24px] items-center gap-1 rounded-[7px] px-2 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                        >
                          <FolderInput className="h-3 w-3" />
                          <span>Move</span>
                        </button>
                        <button
                          type="button"
                          title="Promote to Agent Memory"
                          onClick={() => void handlePromoteMemory(item)}
                          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <Brain className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          title={isStale ? 'Restore to Active & snooze' : 'Snooze timer'}
                          onClick={() => void handleSnooze(item)}
                          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <Clock className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          title={item.pinned ? 'Unstar' : 'Star (exempt from expiration)'}
                          onClick={() => void handleToggleStar(item)}
                          className={`inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
                            item.pinned ? 'text-amber-500' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                          }`}
                        >
                          <Star className="h-3.5 w-3.5" fill={item.pinned ? 'currentColor' : 'none'} />
                        </button>
                        <button
                          type="button"
                          title="Open in full editor"
                          onClick={() => navigate({ kind: 'note', noteId: item.id })}
                          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          title="Move to Trash"
                          onClick={() => void handleTrash(item)}
                          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-rose-500/12 hover:text-rose-500 cursor-pointer"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>

                    {/* Memo Content Body (supports inline interactive todos & local blob image thumbnails) */}
                    <div
                      onClick={() => navigate({ kind: 'note', noteId: item.id })}
                      className="cursor-pointer space-y-1.5"
                    >
                      {item.title && (
                        <div className="text-[14px] font-semibold leading-snug text-[var(--mote-fg)]">
                          {item.title}
                        </div>
                      )}
                      {(item.markdown || item.excerpt) && (() => {
                        const raw = (item.markdown || item.excerpt || '').replace(/\r\n/g, '\n').trim();
                        const lines = raw.split('\n');
                        const hasSpecial = lines.some(
                          (ln) => /^- \[[ xX]\] /.test(ln) || /^!\[[^\]]*\]\(mote-blob:\/\/[a-f0-9]+\)$/.test(ln.trim()),
                        );
                        if (!hasSpecial) {
                          return (
                            <p className="whitespace-pre-wrap break-words text-[13.5px] leading-[1.6] text-[var(--mote-fg)]/88 line-clamp-6">
                              {raw}
                            </p>
                          );
                        }
                        return (
                          <div className="space-y-1 text-[13.5px] leading-[1.6] text-[var(--mote-fg)]/88">
                            {lines.slice(0, 10).map((ln, idx) => {
                              const todoMatch = ln.match(/^- \[([ xX])\] (.*)$/);
                              if (todoMatch) {
                                const checked = todoMatch[1].toLowerCase() === 'x';
                                return (
                                  <div
                                    key={idx}
                                    onClick={(e) => e.stopPropagation()}
                                    className="flex items-start gap-2 py-0.5"
                                  >
                                    <Checkbox
                                      checked={checked}
                                      onChange={(e) => void handleToggleTodoLine(item, idx, e.target.checked)}
                                      aria-label={todoMatch[2]}
                                      className="mt-[3px]"
                                    />
                                    <span className={checked ? 'line-through opacity-55' : ''}>{todoMatch[2]}</span>
                                  </div>
                                );
                              }
                              const imgMatch = ln.trim().match(/^!\[([^\]]*)\]\(mote-blob:\/\/([a-f0-9]+)\)$/);
                              if (imgMatch) {
                                return (
                                  <img
                                    key={idx}
                                    src={api.blobUrl(imgMatch[2])}
                                    alt={imgMatch[1] || 'attachment'}
                                    className="mt-1 max-h-[180px] rounded-[10px] border border-[var(--mote-border)] object-cover"
                                  />
                                );
                              }
                              if (!ln.trim()) return null;
                              return (
                                <p key={idx} className="break-words">
                                  {ln}
                                </p>
                              );
                            })}
                          </div>
                        );
                      })()}
                    </div>

                    {/* Tags row */}
                    {item.tags && item.tags.length > 0 && (
                      <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
                        {item.tags.map((t) => (
                          <button
                            key={t}
                            type="button"
                            onClick={() => setTagFilter(t)}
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
          )}
        </div>
      </div>

      {moveTarget && (
        <MoveToFolderModal
          title={`Move "${moveTarget.title || 'Memo'}" out of Inbox`}
          excludeFolderId={SYS_FOLDER_INBOX_ID}
          onClose={() => setMoveTarget(null)}
          onSelectFolder={(fid) => handleMoveToFolder(fid)}
        />
      )}
    </div>
  );
}

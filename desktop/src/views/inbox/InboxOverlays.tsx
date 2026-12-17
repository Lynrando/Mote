import React from 'react';
import { createPortal } from 'react-dom';
import { Archive, Brain, CheckSquare, ChevronLeft, ChevronRight, Clock, ExternalLink, RefreshCw, RotateCcw, Star, Trash2, X } from 'lucide-react';
import { AnimatedOverlay } from '../../components/AnimatedOverlay';
import { PillSwitch } from '../../components/PillSwitch';
import { SegmentedGlassPill } from '../../components/SegmentedGlassPill';
import type { InboxItem, InboxPolicy } from '../../types/mote';
import type { InboxImageAsset } from './InboxMarkdown';

const STAGE_CONFIGS = [
  { key: 'stale_after_days' as const, label: 'Move Active → Stale after', aria: 'Move Active to Stale after', days: [3, 7, 14, 30] },
  { key: 'auto_delete_after_days' as const, label: 'Move Stale → Trash after', aria: 'Move Stale to Trash after', days: [14, 30, 60, 90] },
];

const POLICY_SWITCHES = [
  { key: 'quick_note_default' as const, label: 'Quick Note defaults to Inbox' },
  { key: 'exempt_favorites' as const, label: 'Starred memos never expire' },
  { key: 'reset_timer_on_edit' as const, label: 'Editing resets timer' },
];

export function InboxPolicyPopover({ open, policy, sweeping, onPatch, onSweep }: {
  open: boolean; policy: InboxPolicy | null; sweeping: boolean;
  onPatch: (patch: Partial<InboxPolicy>) => void; onSweep: () => void;
}) {
  return (
    <AnimatedOverlay open={Boolean(open && policy)} variant="pop-in" testId="inbox-policy-popover" className="mote-glass-popover absolute right-0 top-full z-50 mt-2 w-[340px] max-w-[calc(100vw-24px)] rounded-[18px] p-4">
      {policy && (
        <>
          <div className="mb-3 flex items-center justify-between">
            <span className="text-[13px] font-semibold text-[var(--mote-fg)]">Inbox Lifecycle</span>
            <span className="text-[11px] font-medium text-[var(--mote-muted)]">Always on</span>
          </div>

          <div className="mb-4 flex items-center justify-between gap-1.5 rounded-[12px] bg-[var(--mote-wash-subtle)] px-3 py-2.5 text-[11px]">
            <span className="rounded-full bg-[var(--mote-accent-soft)] px-2 py-0.5 font-semibold text-[var(--mote-accent)]">Active</span>
            <div className="flex flex-1 flex-col items-center text-[10px] text-[var(--mote-muted)]"><span>{`${policy.stale_after_days}d →`}</span><div className="mt-0.5 h-[1px] w-full bg-[var(--mote-border)]" /></div>
            <span className="rounded-full bg-amber-500/14 px-2 py-0.5 font-semibold text-amber-600 dark:text-amber-400">Stale</span>
            <div className="flex flex-1 flex-col items-center text-[10px] text-[var(--mote-muted)]"><span>{`${policy.auto_delete_after_days}d →`}</span><div className="mt-0.5 h-[1px] w-full bg-[var(--mote-border)]" /></div>
            <span className="rounded-full bg-rose-500/14 px-2 py-0.5 font-semibold text-rose-600 dark:text-rose-400">Trash</span>
          </div>

          <div className="space-y-3 text-[12px]">
            {STAGE_CONFIGS.map((st) => (
              <div key={st.key}>
                <div className="mb-1.5 text-[var(--mote-muted)]">{st.label}</div>
                <SegmentedGlassPill ariaLabel={st.aria} value={String(policy[st.key])} onChange={(n) => onPatch({ [st.key]: Number(n) })} surfaceClassName="mote-segment-track" className="w-full" heightClass="h-[30px]" defaultButtonClass="flex-1 text-[11.5px]" options={st.days.map((d) => ({ id: String(d), label: `${d}d` }))} />
              </div>
            ))}
            <div className="space-y-2 border-t border-[var(--mote-border)] pt-2.5">
              {POLICY_SWITCHES.map((sw) => (
                <div key={sw.key} className="flex items-center justify-between">
                  <span className="text-[var(--mote-fg)]">{sw.label}</span>
                  <PillSwitch checked={policy[sw.key]} ariaLabel={sw.label} onChange={(v) => onPatch({ [sw.key]: v })} />
                </div>
              ))}
            </div>
            <div className="flex items-center justify-between border-t border-[var(--mote-border)] pt-2.5">
              <span className="text-[11px] text-[var(--mote-muted)]">Filed notes are never expired</span>
              <button type="button" disabled={sweeping} title="Run auto-expiration check right now" onClick={onSweep} className="inline-flex items-center gap-1 rounded-full bg-[var(--mote-wash-hover)] px-2.5 py-1 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)] cursor-pointer disabled:opacity-50">
                <RefreshCw className={`h-3 w-3 ${sweeping ? 'animate-spin' : ''}`} /><span>Sweep now</span>
              </button>
            </div>
          </div>
        </>
      )}
    </AnimatedOverlay>
  );
}

export function InboxCardMenu({ menuRef, item, x, y, selected, snoozeDays, onAction }: {
  menuRef: React.RefObject<HTMLDivElement | null>; item: InboxItem; x: number; y: number; selected: boolean; snoozeDays: number;
  onAction: (action: 'open' | 'archive' | 'snooze' | 'memory' | 'select' | 'star' | 'trash') => void;
}) {
  const isStale = item.inbox_state === 'stale';
  const baseCls = 'h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 hover:bg-[var(--mote-wash-hover)] cursor-pointer';
  const rows: Array<{ id: 'open' | 'archive' | 'snooze' | 'memory' | 'select'; icon: React.ComponentType<{ className?: string }>; label: string }> = [
    { id: 'open', icon: ExternalLink, label: 'Open in Note Editor' },
    { id: 'archive', icon: isStale ? RotateCcw : Archive, label: isStale ? 'Restore to Active' : 'Archive to Stale' },
    { id: 'snooze', icon: Clock, label: `Snooze (+${snoozeDays}d)` },
    { id: 'memory', icon: Brain, label: 'Promote to Memory' },
    { id: 'select', icon: CheckSquare, label: selected ? 'Deselect' : 'Select' },
  ];

  return createPortal(
    <div ref={menuRef} data-testid="inbox-card-menu" style={{ left: Math.max(8, Math.min(x, window.innerWidth - 220)), top: Math.max(56, Math.min(y, window.innerHeight - 250)) }} className="mote-glass-popover mote-pop-in fixed z-[70] w-[208px] rounded-[16px] p-1.5 text-[12.5px]">
      {rows.map(({ id, icon: Icon, label }) => (
        <button key={id} type="button" onClick={() => onAction(id)} className={`flex text-[var(--mote-fg)] ${baseCls}`}>
          <Icon className="h-3.5 w-3.5 text-[var(--mote-muted)]" /><span>{label}</span>
        </button>
      ))}
      <button type="button" onClick={() => onAction('star')} className={`hidden max-sm:flex text-[var(--mote-fg)] ${baseCls}`}>
        <Star className="h-3.5 w-3.5 text-[var(--mote-muted)]" fill={item.pinned ? 'currentColor' : 'none'} /><span>{item.pinned ? 'Unstar' : 'Star (Exempt)'}</span>
      </button>
      <div className="my-1 hidden max-sm:block border-t border-[var(--mote-border)]" />
      <button type="button" onClick={() => onAction('trash')} className="hidden max-sm:flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-danger)] hover:bg-red-500/10 cursor-pointer">
        <Trash2 className="h-3.5 w-3.5" /><span>Move to Trash</span>
      </button>
    </div>,
    document.body,
  );
}

export function InboxLightbox({ images, index, onStep, onClose }: { images: InboxImageAsset[]; index: number; onStep: (delta: number) => void; onClose: () => void }) {
  const cur = images[index];
  const btnCls = 'inline-flex h-[24px] w-[24px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer';
  return createPortal(
    <div data-testid="inbox-lightbox" onClick={onClose} className="mote-scrim mote-fade-in fixed inset-0 z-[85] flex items-center justify-center p-6">
      <div onClick={(e) => e.stopPropagation()} className="relative flex max-h-[88vh] max-w-[92vw] flex-col items-center gap-3">
        <img src={cur?.src} alt={cur?.alt || 'attachment'} className="max-h-[80vh] max-w-[88vw] rounded-[16px] border border-white/15 object-contain shadow-2xl" />
        <div className="mote-glass-pill flex items-center gap-2 rounded-full px-3 py-1 text-[12px] text-[var(--mote-fg)]">
          {images.length > 1 && <button type="button" aria-label="Previous image" onClick={() => onStep(-1)} className={btnCls}><ChevronLeft className="h-3.5 w-3.5" /></button>}
          <span className="max-w-[260px] truncate">{cur?.alt || 'Image'}{images.length > 1 ? ` (${index + 1}/${images.length})` : ''}</span>
          {images.length > 1 && <button type="button" aria-label="Next image" onClick={() => onStep(1)} className={btnCls}><ChevronRight className="h-3.5 w-3.5" /></button>}
          <button type="button" aria-label="Close lightbox" onClick={onClose} className={`ml-1 ${btnCls}`}><X className="h-3.5 w-3.5" /></button>
        </div>
      </div>
    </div>,
    document.body,
  );
}

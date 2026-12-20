import React from 'react';
import { Check, Folder, Layers, MoreHorizontal, Shapes, Star } from 'lucide-react';
import { MiniNotePreview } from '../../components/MiniNotePreview';
import type {
  Database,
  FolderInfo,
  NotePreview,
  NotePropertyValue,
  NoteSummary,
  PropertyDefinition,
  WhiteboardSummary,
} from '../../types/mote';
import { folderToneForID, formatHumanDate, formatRelativeTime, tagColorClass, unwrapPropValue } from '../../utils/format';
import { adaptSvgForDarkMode } from '../../utils/svg';
import { parsePropertyConfig, resolveOption, resolveOptionDotClass } from '../collections/collectionQuery';
import type { FolderPreviewStats } from './homeFolderStats';

export type HomeItemKind = 'note' | 'board' | 'col' | 'folder';

export interface HomeCardMenuTarget {
  kind: HomeItemKind;
  id: string;
  label: string;
  pinned?: boolean;
}

export function InlineCardRenameInput({
  value,
  onChange,
  onCommit,
  onCancel,
  className,
}: {
  value: string;
  onChange: (next: string) => void;
  onCommit: () => void;
  onCancel: () => void;
  className: string;
}) {
  return (
    <input
      autoFocus
      value={value}
      onClick={(e) => e.stopPropagation()}
      onChange={(e) => onChange(e.target.value)}
      onBlur={onCommit}
      onKeyDown={(e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          onCommit();
        } else if (e.key === 'Escape') {
          e.preventDefault();
          e.stopPropagation();
          onCancel();
        }
      }}
      className={className}
    />
  );
}

export function CardOverflowButton({
  onClick,
  zClass = '',
}: {
  onClick: (e: React.MouseEvent) => void;
  zClass?: string;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`absolute top-[8px] right-[8px] ${zClass} inline-flex h-[24px] w-[24px] scale-[0.88] items-center justify-center rounded-full border-[0.75px] border-[rgba(15,23,42,0.10)] bg-white/88 text-[var(--mote-muted)] opacity-0 shadow-[0_1px_3px_rgba(15,23,42,0.08)] transition-[opacity,transform,color] duration-[220ms] ease-[var(--mote-ease-hover)] group-hover:scale-100 group-hover:opacity-100 focus-visible:scale-100 focus-visible:opacity-100 hover:text-[var(--mote-fg)] active:scale-[0.92] dark:border-[rgba(226,232,240,0.14)] dark:bg-[#1e2a42]/86 dark:shadow-[0_1px_3px_rgba(0,0,0,0.28)] cursor-pointer`}
    >
      <MoreHorizontal className="h-[15px] w-[15px]" />
    </button>
  );
}

function CardBatchCheckbox({
  checked,
  posClass,
  onToggle,
}: {
  checked: boolean;
  posClass: string;
  onToggle: () => void;
}) {
  return (
    <span
      onClick={(e) => {
        e.stopPropagation();
        onToggle();
      }}
      className={`absolute z-30 inline-flex h-[16px] w-[16px] items-center justify-center rounded-[5px] border transition-colors ${posClass} ${
        checked
          ? 'border-[var(--mote-accent)] bg-[var(--mote-accent)] text-white'
          : 'border-[var(--mote-border-strong)] bg-white/85 dark:bg-slate-900/75'
      }`}
    >
      {checked && <Check className="h-3 w-3 stroke-[2.5]" />}
    </span>
  );
}

export const HomeFolderCard = React.memo(function HomeFolderCard({
  folder: f,
  stats,
  isDark,
  batchMode,
  checked,
  renamingDraft,
  frontNotePreview,
  blobUrl,
  onClick,
  onToggleSelect,
  onRenameChange,
  onRenameCommit,
  onRenameCancel,
  onOpenMenu,
}: {
  folder: FolderInfo;
  stats: FolderPreviewStats;
  isDark: boolean;
  batchMode: boolean;
  checked: boolean;
  renamingDraft: string | null;
  frontNotePreview?: NotePreview;
  blobUrl: (sha: string, width?: number) => string;
  onClick: () => void;
  onToggleSelect: () => void;
  onRenameChange: (draft: string) => void;
  onRenameCommit: () => void;
  onRenameCancel: () => void;
  onOpenMenu: (e: React.MouseEvent, target: HomeCardMenuTarget) => void;
}) {
  const tone = folderToneForID(f.id, isDark);
  return (
    <div
      onClick={onClick}
      className={`group relative flex aspect-[5/6] cursor-pointer flex-col justify-end rounded-[22px] transition-transform duration-[280ms] ease-[var(--mote-ease-hover)] ${
        checked ? '' : 'hover:-translate-y-[3.5px] hover:scale-[1.008] active:-translate-y-[0.5px] active:scale-[0.986] active:duration-[105ms]'
      }`}
    >
      {batchMode && <CardBatchCheckbox checked={checked} posClass="top-[28px] left-[12px]" onToggle={onToggleSelect} />}

      {/* Refined 6-Tone Ear-Tab Back-Plate (r=20, soft calibrated glass stroke) */}
      <svg aria-hidden viewBox="0 0 250 300" className="pointer-events-none absolute inset-0 h-full w-full">
        <defs>
          <linearGradient id={`folder-bg-${f.id}`} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={tone.backTop} />
            <stop offset="100%" stopColor={tone.backBottom} />
          </linearGradient>
        </defs>
        <path
          d="M 22 1 H 80 C 95 1 99 17 114 17 H 228 C 239.6 17 249 26.4 249 38 V 278 C 249 289.6 239.6 299 228 299 H 22 C 10.4 299 1 289.6 1 278 V 22 C 1 10.4 10.4 1 22 1 Z"
          fill={`url(#folder-bg-${f.id})`}
          stroke={checked ? 'var(--mote-accent)' : tone.backStroke}
          strokeWidth={checked ? '1.5' : '0.75'}
        />
      </svg>

      {/* Dynamic 0..3 Peeking Paper Sheets (taller 72% height + soft bottom optical fade — never hard-chopped) */}
      {stats.sheetCount > 0 ? (
        <div className="pointer-events-none absolute inset-0 z-10 overflow-visible">
          {stats.sheetCount >= 3 && (
            <div className="absolute left-[10%] top-[10.5%] h-[70%] w-[80%] -translate-x-[3%] -rotate-[2.6deg] overflow-hidden rounded-[12px] border-[0.75px] border-black/[0.06] bg-white/[0.84] p-[11px] transition-transform duration-[360ms] ease-[var(--mote-ease-hover)] group-hover:-translate-x-[5.4%] group-hover:-translate-y-[4.5%] group-hover:-rotate-[4.6deg] dark:border-white/[0.08] dark:bg-[#1c263b]/[0.76]">
              <div className="h-[4px] w-[52%] rounded-full bg-black/[0.09] dark:bg-white/[0.14]" />
              <div className="mt-[6px] space-y-[5px]">
                <div className="h-[3px] w-[84%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
                <div className="h-[3px] w-[72%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
              </div>
            </div>
          )}
          {stats.sheetCount >= 2 && (
            <div className="absolute left-[10%] top-[12.5%] h-[70%] w-[80%] translate-x-[2.6%] rotate-[2.1deg] overflow-hidden rounded-[12px] border-[0.75px] border-black/[0.06] bg-white/[0.88] p-[11px] shadow-[0_3px_10px_rgba(0,0,0,0.06)] transition-transform duration-[320ms] ease-[var(--mote-ease-hover)] group-hover:translate-x-[5%] group-hover:-translate-y-[5%] group-hover:rotate-[3.9deg] dark:border-white/[0.09] dark:bg-[#1d273d]/[0.84] dark:shadow-[0_4px_12px_rgba(0,0,0,0.34)]">
              <div className="h-[4px] w-[58%] rounded-full bg-black/[0.09] dark:bg-white/[0.14]" />
              <div className="mt-[6px] space-y-[5px]">
                <div className="h-[3px] w-[88%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
                <div className="h-[3px] w-[74%] rounded-full bg-black/[0.05] dark:bg-white/[0.09]" />
              </div>
            </div>
          )}

          {/* Front Paper Sheet: 4 Live Recursive Preview Modes with soft bottom fade into frosted pocket */}
          <div className="absolute left-[10%] top-[14.8%] h-[72%] w-[80%] overflow-hidden rounded-[12px] border-[0.75px] border-black/[0.07] bg-white/[0.95] px-[12px] py-[11px] shadow-[0_4px_12px_rgba(15,23,42,0.07)] transition-transform duration-[280ms] ease-[var(--mote-ease-hover)] group-hover:-translate-y-[6%] dark:border-white/[0.10] dark:bg-[#192236]/[0.93] dark:shadow-[0_6px_16px_rgba(0,0,0,0.38)]">
            <div className="mote-paper-fade h-full overflow-hidden">
              {stats.previewKind === 'note' && (
                <>
                  <div className="truncate text-[11.5px] font-semibold leading-[15px] text-[var(--mote-fg)]">
                    {stats.previewTitle}
                  </div>
                  {frontNotePreview && frontNotePreview.blocks.length > 0 ? (
                    <div className="mt-[4px] overflow-hidden">
                      <MiniNotePreview
                        blocks={frontNotePreview.blocks}
                        maxBlocks={6}
                        compact
                        isDark={isDark}
                        blobUrl={(sha) => blobUrl(sha, 240)}
                      />
                    </div>
                  ) : stats.previewExcerpt ? (
                    <p className="mt-[4px] line-clamp-5 text-[8.5px] leading-[12.5px] text-[var(--mote-muted)]">
                      {stats.previewExcerpt}
                    </p>
                  ) : (
                    <div className="mt-2 space-y-1.5 opacity-50">
                      <div className="h-1.5 w-4/5 rounded-full bg-[var(--mote-muted)]/35" />
                      <div className="h-1.5 w-3/5 rounded-full bg-[var(--mote-muted)]/25" />
                    </div>
                  )}
                </>
              )}

              {stats.previewKind === 'col' && (
                <div className="flex flex-col gap-[4px]">
                  <div className="flex items-center gap-[4px]">
                    <Layers className="h-[11px] w-[11px] shrink-0 text-[var(--mote-accent)]" />
                    <span className="truncate text-[11px] font-semibold leading-[14px] text-[var(--mote-fg)]">
                      {stats.previewTitle}
                    </span>
                  </div>
                  <div className="overflow-hidden rounded-[6px] border-[0.5px] border-[var(--mote-border)]">
                    <div className="bg-[var(--mote-surface-subtle)] px-[6px] py-[2.5px] text-[7.5px] text-[var(--mote-placeholder)]">
                      Name
                    </div>
                    {stats.previewColRows.length > 0 ? (
                      stats.previewColRows.map((rowTitle, ri) => (
                        <div
                          key={ri}
                          className="truncate border-t-[0.5px] border-[var(--mote-border)] px-[6px] py-[3px] text-[8px] font-medium text-[var(--mote-fg)]"
                        >
                          {rowTitle}
                        </div>
                      ))
                    ) : (
                      <div className="border-t-[0.5px] border-[var(--mote-border)] px-[6px] py-[3px] text-[8px] text-[var(--mote-placeholder)]">
                        Empty
                      </div>
                    )}
                  </div>
                </div>
              )}

              {stats.previewKind === 'board' && (
                <div className="flex flex-col gap-[5px]">
                  <div className="flex items-center gap-[4px]">
                    <Shapes className="h-[11px] w-[11px] shrink-0 text-[var(--mote-muted)]" />
                    <span className="truncate text-[11px] font-semibold leading-[14px] text-[var(--mote-fg)]">
                      {stats.previewTitle}
                    </span>
                  </div>
                  <div className="flex h-[92px] w-full items-center justify-center overflow-hidden rounded-[8px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] p-[5px]">
                    {stats.previewBoardSvg ? (
                      <div
                        className="h-full w-full [&>svg]:h-full [&>svg]:w-full"
                        dangerouslySetInnerHTML={{ __html: adaptSvgForDarkMode(stats.previewBoardSvg, isDark) }}
                      />
                    ) : (
                      <Shapes className="h-4 w-4 text-[var(--mote-muted)]/60" />
                    )}
                  </div>
                </div>
              )}

              {stats.previewKind === 'subfolders' && (
                <div className="space-y-[6px]">
                  {stats.previewSubfolders.map((sf, sfi) => (
                    <div key={sfi} className="flex items-center gap-[5px]">
                      <Folder className="h-[10.5px] w-[10.5px] shrink-0" style={{ color: tone.accent }} />
                      <span className="min-w-0 flex-1 truncate text-[9.5px] font-medium text-[var(--mote-fg)]">
                        {sf.name}
                      </span>
                      <span className="shrink-0 text-[8px] tabular-nums text-[var(--mote-muted)]">{sf.count}</span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        </div>
      ) : (
        <div className="pointer-events-none absolute inset-0 z-10">
          <div className="absolute left-[13%] top-[20%] flex h-[44%] w-[74%] items-center justify-center rounded-[12px] border border-dashed border-black/[0.08] dark:border-white/[0.10]">
            <span className="text-[10px] font-medium text-[var(--mote-muted)]/65">Empty</span>
          </div>
        </div>
      )}

      {/* Lower 32% Refined Frosted Acrylic Pocket (low silhouette, soft hairline specular, zero glaring white rim) */}
      <div
        className="absolute right-0 bottom-0 left-0 z-20 flex h-[32%] origin-bottom flex-col justify-end overflow-hidden rounded-[22px] pt-2.5 pr-[12px] pb-[13px] pl-[15px] transition-transform duration-[280ms] ease-[var(--mote-ease-hover)] group-hover:translate-y-[1.5px]"
        style={{
          background: `linear-gradient(180deg, ${tone.pocketRawTop} 0%, ${tone.pocketRawMid} 52%, ${tone.pocketRawBottom} 100%)`,
          WebkitBackdropFilter: 'blur(16px) saturate(165%)',
          backdropFilter: 'blur(16px) saturate(165%)',
          border: checked ? '1.6px solid var(--mote-accent)' : `0.75px solid ${tone.rim}`,
          boxShadow: isDark
            ? 'inset 0 1px 0 rgba(255,255,255,0.16), 0 10px 24px -6px rgba(0,0,0,0.42)'
            : 'inset 0 1.25px 0 rgba(255,255,255,0.92), 0 8px 20px -6px rgba(15,23,42,0.09)',
        }}
      >
        {/* Whisper-soft diagonal optical sheen */}
        <div
          aria-hidden
          className="pointer-events-none absolute inset-0"
          style={{
            background: isDark
              ? 'linear-gradient(135deg, rgba(255,255,255,0.07) 0%, transparent 48%, rgba(255,255,255,0.03) 100%)'
              : 'linear-gradient(135deg, rgba(255,255,255,0.34) 0%, rgba(255,255,255,0.06) 46%, rgba(255,255,255,0.18) 100%)',
          }}
        />

        <div className="relative flex items-end justify-between gap-2">
          <div className="min-w-0">
            {renamingDraft !== null ? (
              <InlineCardRenameInput
                value={renamingDraft}
                onChange={onRenameChange}
                onCommit={onRenameCommit}
                onCancel={onRenameCancel}
                className="mote-inline-input w-full rounded-[6px] px-1.5 -mx-1.5 text-[14.5px] font-semibold leading-[19px] text-[var(--mote-fg)]"
              />
            ) : (
              <div className="truncate text-[14.5px] font-semibold leading-[19px] text-[var(--mote-fg)]">{f.name}</div>
            )}
            <div className="mt-0.5 flex items-center gap-[6px] text-[11.5px] leading-[15px] text-[var(--mote-muted)]">
              <span>{stats.countLabel}</span>
              {(stats.hasFolders || stats.hasCols || stats.hasBoards) && (
                <span className="inline-flex items-center gap-[3.5px] opacity-72">
                  {stats.hasFolders && <Folder className="h-[10px] w-[10px]" />}
                  {stats.hasCols && <Layers className="h-[10px] w-[10px]" />}
                  {stats.hasBoards && <Shapes className="h-[10px] w-[10px]" />}
                </span>
              )}
            </div>
          </div>

          {!batchMode && (
            <button
              type="button"
              onClick={(e) => onOpenMenu(e, { kind: 'folder', id: f.id, label: f.name })}
              className="inline-flex h-[24px] w-[24px] shrink-0 scale-[0.88] items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-[opacity,transform,color,background-color] duration-[220ms] ease-[var(--mote-ease-hover)] group-hover:scale-100 group-hover:opacity-100 focus-visible:scale-100 focus-visible:opacity-100 hover:bg-black/8 hover:text-[var(--mote-fg)] active:scale-[0.92] dark:hover:bg-white/12 cursor-pointer"
            >
              <MoreHorizontal className="h-[15px] w-[15px]" />
            </button>
          )}
        </div>
      </div>
    </div>
  );
});

export const HomeCollectionCard = React.memo(function HomeCollectionCard({
  collection: c,
  records: colRecords,
  properties: colProps,
  propValByNote,
  isDark,
  batchMode,
  checked,
  renamingDraft,
  onClick,
  onToggleSelect,
  onRenameChange,
  onRenameCommit,
  onRenameCancel,
  onOpenMenu,
}: {
  collection: Database;
  records: NoteSummary[];
  properties: PropertyDefinition[];
  propValByNote: Map<string, Record<string, NotePropertyValue>>;
  isDark: boolean;
  batchMode: boolean;
  checked: boolean;
  renamingDraft: string | null;
  onClick: (e: React.MouseEvent) => void;
  onToggleSelect: () => void;
  onRenameChange: (draft: string) => void;
  onRenameCommit: () => void;
  onRenameCancel: () => void;
  onOpenMenu: (e: React.MouseEvent, target: HomeCardMenuTarget) => void;
}) {
  const badgeProp = colProps.find((p) => p.type === 'select' || p.type === 'status') ?? null;
  const dateProp = colProps.find((p) => p.type === 'date') ?? null;
  const badgeOpts = badgeProp ? parsePropertyConfig(badgeProp.config_json).options : [];

  return (
    <div onClick={onClick} className="group relative aspect-[5/6] cursor-pointer pt-[7px]">
      {/* Signature Peeking Offset Lavender-Glass Ledger Back-Sheet (1:1 home_cards.go: 0.75px border, -1.5px hover) */}
      <div
        aria-hidden
        className="pointer-events-none absolute top-[1px] right-[12px] left-[12px] h-[36px] rounded-[19px] border-[0.75px] transition-transform duration-[280ms] ease-[var(--mote-ease-hover)] group-hover:-translate-y-[1.5px]"
        style={{
          background: isDark ? 'rgba(114, 92, 184, 0.24)' : 'rgba(164, 146, 228, 0.24)',
          borderColor: isDark ? 'rgba(196, 181, 253, 0.16)' : 'rgba(124, 104, 198, 0.16)',
        }}
      />

      <div
        className={`mote-card relative flex h-full flex-col overflow-hidden rounded-[22px] ${
          checked
            ? 'shadow-[0_0_0_1.6px_var(--mote-accent),0_0_0_3.5px_var(--mote-accent-soft)]'
            : 'mote-card-interactive'
        }`}
      >
        {batchMode && <CardBatchCheckbox checked={checked} posClass="top-[12px] left-[12px]" onToggle={onToggleSelect} />}

        {/* Full-Bleed Subtle Top Header Band (0.5px bottom border, 1:1 home_cards.go) */}
        <div className="relative flex items-center justify-between gap-2 border-b-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] py-[10px] pr-[12px] pl-[14px]">
          <div className={`flex min-w-0 items-center gap-[8px] ${batchMode ? 'pl-[22px]' : ''}`}>
            <span className="inline-flex h-[20px] w-[20px] shrink-0 items-center justify-center rounded-[6px] bg-[var(--mote-accent-soft)] text-[#007aff] dark:text-[#93c5fd]">
              <Layers className="h-[12.5px] w-[12.5px]" />
            </span>
            {renamingDraft !== null ? (
              <InlineCardRenameInput
                value={renamingDraft}
                onChange={onRenameChange}
                onCommit={onRenameCommit}
                onCancel={onRenameCancel}
                className="mote-inline-input min-w-0 flex-1 rounded-[6px] px-1.5 -mx-1.5 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]"
              />
            ) : (
              <span className="truncate text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]">{c.name}</span>
            )}
          </div>
          <span
            className={`inline-flex h-[20px] w-[24px] shrink-0 items-center justify-end text-[11px] tabular-nums text-[var(--mote-muted)] transition-opacity ${
              batchMode ? '' : 'group-hover:opacity-0'
            }`}
          >
            {colRecords.length}
          </span>
          {!batchMode && <CardOverflowButton onClick={(e) => onOpenMenu(e, { kind: 'col', id: c.id, label: c.name })} />}
        </div>

        {/* 3-Column Miniature Table Preview (1:1 home_cards.go: 8px normal-case header, 3.5px row pad, 8.5px titles) */}
        <div data-mote-card-preview className="flex min-h-0 flex-1 flex-col gap-[3px] px-[12px] py-[8px]">
          <div className="flex items-center gap-[4px] border-b-[0.5px] border-[var(--mote-border)] pb-[4px] text-[8px] font-normal text-[var(--mote-placeholder)]">
            <span className="min-w-0 flex-1 truncate">Name</span>
            {badgeProp && <span className="w-[46px] shrink-0 truncate">{badgeProp.name}</span>}
            <span className="shrink-0 truncate text-right">{dateProp ? dateProp.name : 'Updated'}</span>
          </div>
          {colRecords.length === 0 ? (
            <div className="py-[10px] text-[9px] leading-[13px] text-[var(--mote-placeholder)]">No records yet</div>
          ) : (
            <div className="flex flex-col">
              {colRecords.slice(0, 5).map((rec) => {
                const recProps = propValByNote.get(rec.id);
                const rawBadge = badgeProp ? unwrapPropValue(recProps?.[badgeProp.id]?.value_json) : null;
                const opt = badgeProp ? resolveOption(badgeOpts, rawBadge) : null;
                const dotCls = opt ? resolveOptionDotClass(opt.color, opt.label) : 'bg-[var(--mote-muted)]/40';
                const rawDate = dateProp ? unwrapPropValue(recProps?.[dateProp.id]?.value_json) : null;
                const dateLabel = rawDate ? formatHumanDate(String(rawDate)).label : formatRelativeTime(rec.updated_at);
                return (
                  <div
                    key={rec.id}
                    className="flex items-center gap-[4px] border-b-[0.5px] border-[var(--mote-border)]/75 py-[3.5px] last:border-b-0"
                  >
                    <span className="min-w-0 flex-1 truncate text-[8.5px] font-medium text-[var(--mote-fg)]">
                      {rec.title || 'Untitled'}
                    </span>
                    {badgeProp && (
                      <span className="inline-flex w-[46px] shrink-0 items-center gap-[3px] truncate text-[8px] text-[var(--mote-muted)]">
                        {opt && <span className={`h-[5px] w-[5px] shrink-0 rounded-full ${dotCls}`} />}
                        <span className="truncate">{opt?.label || '—'}</span>
                      </span>
                    )}
                    <span className="shrink-0 truncate text-right text-[8px] tabular-nums text-[var(--mote-placeholder)]">
                      {dateLabel}
                    </span>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
});

export const HomeCanvasCard = React.memo(function HomeCanvasCard({
  whiteboard: w,
  isDark,
  batchMode,
  checked,
  renamingDraft,
  onClick,
  onHover,
  onHoverEnd,
  onToggleSelect,
  onRenameChange,
  onRenameCommit,
  onRenameCancel,
  onOpenMenu,
}: {
  whiteboard: WhiteboardSummary;
  isDark: boolean;
  batchMode: boolean;
  checked: boolean;
  renamingDraft: string | null;
  onClick: (e: React.MouseEvent) => void;
  onHover?: () => void;
  onHoverEnd?: () => void;
  onToggleSelect: () => void;
  onRenameChange: (draft: string) => void;
  onRenameCommit: () => void;
  onRenameCancel: () => void;
  onOpenMenu: (e: React.MouseEvent, target: HomeCardMenuTarget) => void;
}) {
  const adapted = w.thumbnail_svg ? adaptSvgForDarkMode(w.thumbnail_svg, isDark) : '';
  return (
    <div
      onMouseEnter={onHover}
      onMouseLeave={onHoverEnd}
      onClick={onClick}
      className={`mote-card group relative flex aspect-[5/6] cursor-pointer flex-col gap-[6px] overflow-hidden rounded-[22px] pt-[13px] pr-[13px] pb-[8px] pl-[13px] ${
        checked
          ? 'shadow-[0_0_0_1.6px_var(--mote-accent),0_0_0_3.5px_var(--mote-accent-soft)]'
          : 'mote-card-interactive'
      }`}
    >
      {batchMode && <CardBatchCheckbox checked={checked} posClass="top-[16px] left-[14px]" onToggle={onToggleSelect} />}

      {!batchMode && (
        <CardOverflowButton
          zClass="z-20"
          onClick={(e) => onOpenMenu(e, { kind: 'board', id: w.id, label: w.title, pinned: Boolean(w.pinned) })}
        />
      )}

      {/* 1. Top Header Row: Title (left), Shapes icon cross-fades cleanly with hover ⋯ button (0pt reflow) */}
      <div className={`flex items-center justify-between gap-1.5 ${batchMode ? 'pl-[24px]' : ''}`}>
        {renamingDraft !== null ? (
          <InlineCardRenameInput
            value={renamingDraft}
            onChange={onRenameChange}
            onCommit={onRenameCommit}
            onCancel={onRenameCancel}
            className="mote-inline-input min-w-0 flex-1 rounded-[6px] px-1.5 -mx-1.5 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]"
          />
        ) : (
          <span className="min-w-0 flex-1 truncate text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]">
            {w.title}
          </span>
        )}
        <Shapes
          className={`h-[13px] w-[13px] shrink-0 text-[var(--mote-muted)] transition-opacity ${
            batchMode ? '' : 'group-hover:opacity-0'
          }`}
        />
      </div>

      {/* 2. Inset Studio Artboard Frame (p=3px, 4px crop marks, transparent empty placeholder) */}
      <div data-mote-card-preview className="relative flex min-h-0 flex-1 items-center justify-center overflow-hidden rounded-[10px] bg-[var(--mote-surface-subtle)] p-[3px]">
        <span aria-hidden className="pointer-events-none absolute top-[4px] left-[4px] h-[5px] w-[5px] border-t border-l border-[var(--mote-muted)]/45" />
        <span aria-hidden className="pointer-events-none absolute top-[4px] right-[4px] h-[5px] w-[5px] border-t border-r border-[var(--mote-muted)]/45" />
        <span aria-hidden className="pointer-events-none absolute bottom-[4px] left-[4px] h-[5px] w-[5px] border-b border-l border-[var(--mote-muted)]/45" />
        <span aria-hidden className="pointer-events-none absolute right-[4px] bottom-[4px] h-[5px] w-[5px] border-r border-b border-[var(--mote-muted)]/45" />

        {adapted ? (
          <div className="h-full w-full [&>svg]:h-full [&>svg]:w-full" dangerouslySetInnerHTML={{ __html: adapted }} />
        ) : (
          <div className="flex flex-col items-center gap-1.5">
            <div className="flex h-[46px] w-[68px] items-center justify-center rounded-[8px] border-[0.75px] border-[var(--mote-border)]">
              <Shapes className="h-[18px] w-[18px] text-[var(--mote-muted)]" />
            </div>
            <span className="text-[9.5px] text-[var(--mote-muted)]">Empty canvas</span>
          </div>
        )}
      </div>

      {/* 3. 18px Bottom Footer Strip */}
      <div className="flex h-[18px] items-center justify-between gap-2">
        <span className="truncate text-[10px] text-[var(--mote-muted)] opacity-0 transition-opacity duration-[220ms] ease-[var(--mote-ease-hover)] group-hover:opacity-100">
          Edited {formatRelativeTime(w.updated_at)}
        </span>
        {w.pinned && (
          <span className="inline-flex h-[18px] w-[20px] shrink-0 items-center justify-center rounded-full bg-[var(--mote-amber-soft)] text-[#f59e0b] dark:text-[#fbbf24]">
            <Star className="h-[11px] w-[11px]" fill="currentColor" />
          </span>
        )}
      </div>
    </div>
  );
});

export const HomeNoteCard = React.memo(function HomeNoteCard({
  note: n,
  preview,
  activeTag,
  folderName,
  isDark,
  batchMode,
  checked,
  renamingDraft,
  blobUrl,
  onClick,
  onHover,
  onHoverEnd,
  onToggleSelect,
  onRenameChange,
  onRenameCommit,
  onRenameCancel,
  onOpenMenu,
  onSelectTag,
}: {
  note: NoteSummary;
  preview: NotePreview | undefined;
  activeTag: string | null;
  folderName: string;
  isDark: boolean;
  batchMode: boolean;
  checked: boolean;
  renamingDraft: string | null;
  blobUrl: (sha: string, width?: number) => string;
  onClick: (e: React.MouseEvent) => void;
  onHover?: () => void;
  onHoverEnd?: () => void;
  onToggleSelect: () => void;
  onRenameChange: (draft: string) => void;
  onRenameCommit: () => void;
  onRenameCancel: () => void;
  onOpenMenu: (e: React.MouseEvent, target: HomeCardMenuTarget) => void;
  onSelectTag: (tag: string) => void;
}) {
  const visibleTags = (n.tags || []).slice(0, 2);
  const extraTags = Math.max(0, (n.tags || []).length - 2);
  const previewBlocks = preview?.blocks || [];
  const coverHash = n.cover_blob_hash || preview?.cover_blob_hash || '';
  const coverAlreadyInBlocks =
    Boolean(coverHash) && previewBlocks.some((b) => b.kind === 'image' && b.blob_hash === coverHash);
  const showCover = Boolean(coverHash && !coverAlreadyInBlocks);

  return (
    <div
      onMouseEnter={onHover}
      onMouseLeave={onHoverEnd}
      onClick={onClick}
      className={`mote-card group relative flex aspect-[5/6] cursor-pointer flex-col justify-between gap-[5px] overflow-hidden rounded-[22px] pt-[14px] pr-[15px] pb-[8px] pl-[15px] ${
        checked
          ? 'shadow-[0_0_0_1.6px_var(--mote-accent),0_0_0_3.5px_var(--mote-accent-soft)]'
          : 'mote-card-interactive'
      }`}
    >
      {batchMode && <CardBatchCheckbox checked={checked} posClass="top-[16px] left-[14px]" onToggle={onToggleSelect} />}

      {!batchMode && (
        <CardOverflowButton
          zClass="z-20"
          onClick={(e) => onOpenMenu(e, { kind: 'note', id: n.id, label: n.title || 'Untitled', pinned: n.pinned })}
        />
      )}

      <div className="flex min-h-0 flex-1 flex-col gap-[5px] overflow-hidden">
        <div className={`${batchMode ? 'pl-[24px]' : 'pr-[22px]'}`}>
          {renamingDraft !== null ? (
            <InlineCardRenameInput
              value={renamingDraft}
              onChange={onRenameChange}
              onCommit={onRenameCommit}
              onCancel={onRenameCancel}
              className="mote-inline-input w-full rounded-[6px] px-1.5 -mx-1.5 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]"
            />
          ) : (
            <h3 className="line-clamp-2 text-[13.5px] font-semibold leading-[18px] text-[var(--mote-fg)]">
              {n.title || 'Untitled'}
            </h3>
          )}
        </div>

        {showCover && (
          <img
            src={blobUrl(coverHash, 320)}
            alt=""
            loading="lazy"
            className="h-[54px] w-full shrink-0 rounded-[6px] border-[0.5px] border-[var(--mote-border)] object-cover"
          />
        )}
        <div data-mote-card-preview className="mote-card-fade min-h-0 flex-1 overflow-hidden">
          {previewBlocks.length > 0 ? (
            <MiniNotePreview
              blocks={previewBlocks}
              maxBlocks={9}
              compact={false}
              isDark={isDark}
              blobUrl={(sha) => blobUrl(sha, 320)}
            />
          ) : n.excerpt ? (
            <p className="m-0 text-[9px] leading-[13.5px] text-[var(--mote-muted)]">{n.excerpt}</p>
          ) : (
            <p className="m-0 text-[9px] leading-[13px] text-[var(--mote-placeholder)]">Empty note</p>
          )}
        </div>
      </div>

      {/* Borderless 18px Footer: Folder path on Tag view, OR #tag pills / hover "Edited …" + star pill */}
      <div className="flex h-[18px] shrink-0 items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-[4px] overflow-hidden">
          {activeTag && folderName ? (
            <span className="inline-flex min-w-0 items-center gap-1 text-[10px] text-[var(--mote-muted)]">
              <Folder className="h-[10.5px] w-[10.5px] shrink-0" />
              <span className="truncate">{folderName}</span>
            </span>
          ) : visibleTags.length > 0 ? (
            <>
              {visibleTags.map((t) => (
                <button
                  key={t}
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onSelectTag(t);
                  }}
                  className={`inline-flex h-[17px] shrink-0 items-center rounded-full border-0 px-[6px] text-[10px] font-medium whitespace-nowrap cursor-pointer ${tagColorClass(t)}`}
                >
                  #{t}
                </button>
              ))}
              {extraTags > 0 && <span className="text-[10px] text-[var(--mote-muted)]">+{extraTags}</span>}
            </>
          ) : (
            <span className="truncate text-[10px] text-[var(--mote-muted)] opacity-0 transition-opacity duration-[220ms] ease-[var(--mote-ease-hover)] group-hover:opacity-100">
              Edited {formatRelativeTime(n.updated_at)}
            </span>
          )}
        </div>
        {n.pinned && (
          <span className="inline-flex h-[18px] w-[20px] shrink-0 items-center justify-center rounded-full bg-[var(--mote-amber-soft)] text-[#f59e0b] dark:text-[#fbbf24]">
            <Star className="h-[11px] w-[11px]" fill="currentColor" />
          </span>
        )}
      </div>
    </div>
  );
});

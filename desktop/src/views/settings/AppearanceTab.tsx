import React from 'react';
import { SegmentedGlassPill } from '../../components/SegmentedGlassPill';
import type { UIPrefs } from '../../types/mote';

/* -------------------------------------------------------------------------- */
/* 1:1 MyGo Appearance Preview Cards (56%->44% diagonal split, no checkmark)  */
/* -------------------------------------------------------------------------- */

function MiniWindowThemePreview({ mode }: { mode: 'system' | 'light' | 'dark' }) {
  const renderDesktopMock = (dark: boolean) => (
    <div
      className={`absolute inset-0 flex gap-[5px] p-[7px] ${
        dark
          ? 'bg-gradient-to-br from-[#0e1526] via-[#121928] to-[#1a1628]'
          : 'bg-gradient-to-br from-[#eef4fc] via-[#f4f7fc] to-[#f7eff9]'
      }`}
    >
      <div
        className={`flex w-[32%] flex-col gap-[4px] rounded-[6px] p-[5px] ${
          dark
            ? 'bg-white/[0.08] ring-1 ring-inset ring-white/[0.10]'
            : 'bg-white/75 ring-1 ring-inset ring-black/[0.06]'
        }`}
      >
        <div className="flex items-center gap-[2.5px] pb-[2px]">
          <span className="h-[4px] w-[4px] rounded-full bg-[#ff5f57]" />
          <span className="h-[4px] w-[4px] rounded-full bg-[#febc2e]" />
          <span className="h-[4px] w-[4px] rounded-full bg-[#28c840]" />
        </div>
        <div className={`h-[4px] w-full rounded-full ${dark ? 'bg-white/22' : 'bg-black/14'}`} />
        <div className={`h-[3.5px] w-4/5 rounded-full ${dark ? 'bg-white/12' : 'bg-black/8'}`} />
        <div className={`h-[3.5px] w-3/4 rounded-full ${dark ? 'bg-white/12' : 'bg-black/8'}`} />
        <div className={`mt-auto h-[3.5px] w-2/3 rounded-full ${dark ? 'bg-white/10' : 'bg-black/7'}`} />
      </div>

      <div className="flex flex-1 flex-col gap-[5px] pt-[2px]">
        <div className="flex items-center justify-between">
          <div className={`h-[7px] w-[42%] rounded-full ${dark ? 'bg-white/12' : 'bg-white/80'}`} />
          <div className={`h-[7px] w-[22%] rounded-full ${dark ? 'bg-white/12' : 'bg-white/80'}`} />
        </div>
        <div
          className={`flex flex-1 flex-col gap-[4.5px] rounded-[6px] p-[7px] ${
            dark
              ? 'bg-white/[0.06] ring-1 ring-inset ring-white/[0.08]'
              : 'bg-white/88 ring-1 ring-inset ring-black/[0.05]'
          }`}
        >
          <div className={`h-[5px] w-[58%] rounded-full ${dark ? 'bg-white/45' : 'bg-black/32'}`} />
          <div className={`h-[3.5px] w-[92%] rounded-full ${dark ? 'bg-white/18' : 'bg-black/12'}`} />
          <div className={`h-[3.5px] w-[84%] rounded-full ${dark ? 'bg-white/18' : 'bg-black/12'}`} />
          <div className={`h-[3.5px] w-[66%] rounded-full ${dark ? 'bg-white/14' : 'bg-black/9'}`} />
        </div>
      </div>
    </div>
  );

  return (
    <div className="relative h-[104px] w-full overflow-hidden rounded-[8px] border-[0.75px] border-black/10 dark:border-white/12">
      {mode === 'system' ? (
        <>
          {renderDesktopMock(false)}
          <div
            className="absolute inset-0"
            style={{ clipPath: 'polygon(56% 0, 100% 0, 100% 100%, 44% 100%)' }}
          >
            {renderDesktopMock(true)}
          </div>
          <svg aria-hidden viewBox="0 0 100 100" preserveAspectRatio="none" className="pointer-events-none absolute inset-0 h-full w-full">
            <line x1="56" y1="0" x2="44" y2="100" stroke="rgba(148,163,184,0.45)" strokeWidth="0.9" vectorEffect="non-scaling-stroke" />
          </svg>
        </>
      ) : (
        renderDesktopMock(mode === 'dark')
      )}
    </div>
  );
}

function MiniWindowWidthPreview({ width }: { width: 'standard' | 'wide' | 'full' }) {
  const colPct = width === 'standard' ? 'w-[46%]' : width === 'wide' ? 'w-[72%]' : 'w-[88%]';
  const showGuides = width !== 'full';
  return (
    <div className="relative flex h-[104px] w-full flex-col overflow-hidden rounded-[8px] border-[0.75px] border-[var(--mote-border)] bg-[var(--mote-surface-solid)]">
      {/* Subtle window header bar */}
      <div className="flex h-[16px] shrink-0 items-center gap-[3px] border-b border-[var(--mote-border)]/70 px-[7px]">
        <span className="h-[4px] w-[4px] rounded-full bg-[#ff5f57]/80" />
        <span className="h-[4px] w-[4px] rounded-full bg-[#febc2e]/80" />
        <span className="h-[4px] w-[4px] rounded-full bg-[#28c840]/80" />
      </div>
      <div className="relative flex flex-1 flex-col items-center justify-center px-2 py-2">
        <div
          className={`flex h-full flex-col justify-center gap-[4.5px] transition-[width] duration-[var(--mote-dur-normal)] ease-[var(--mote-ease-spring)] ${colPct} ${
            showGuides ? 'border-x border-dashed border-[var(--mote-border)]/80 px-[6px]' : 'px-[4px]'
          }`}
        >
          <div className="h-[5px] w-[52%] rounded-full bg-[var(--mote-fg)]/35" />
          <div className="h-[3px] w-full rounded-full bg-[var(--mote-fg)]/16" />
          <div className="h-[3px] w-[92%] rounded-full bg-[var(--mote-fg)]/16" />
          <div className="h-[3px] w-[78%] rounded-full bg-[var(--mote-fg)]/14" />
          <div className="mt-[2px] flex h-[14px] w-full items-center gap-[4px] rounded-[4px] border border-[var(--mote-accent)]/25 bg-[var(--mote-accent-soft)]/70 px-[4px]">
            <span className="h-[7px] w-[2px] rounded-full bg-[var(--mote-accent)]" />
            <span className="h-[2.5px] w-[62%] rounded-full bg-[var(--mote-accent)]/55" />
          </div>
        </div>
      </div>
    </div>
  );
}

export function AppearanceTab({
  prefs,
  updatePrefs,
}: {
  prefs: UIPrefs;
  updatePrefs: (patch: Partial<UIPrefs>) => Promise<void>;
}) {
  return (
    <div key="appearance" className="mote-card mote-view-in divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
      {/* Section 1: Theme (NO subtitle, NO checkmark circle) */}
      <div className="space-y-[10px] px-[20px] py-[13px]">
        <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Theme</div>
        <div className="grid grid-cols-3 gap-[14px]">
          {(
            [
              ['system', 'System'],
              ['light', 'Light'],
              ['dark', 'Dark'],
            ] as const
          ).map(([mode, label]) => {
            const selected = prefs.theme_mode === mode;
            return (
              <button
                key={mode}
                type="button"
                onClick={() => void updatePrefs({ theme_mode: mode })}
                className={`flex flex-col items-center gap-[7px] rounded-[14px] border-[1.5px] p-[6px] transition-[scale,border-color,background-color,box-shadow] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-spring)] active:scale-[0.975] cursor-pointer ${
                  selected
                    ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] shadow-[0_0_0_2.5px_rgba(0,122,255,0.20)]'
                    : 'border-white/70 bg-[var(--mote-surface-subtle)] shadow-[0_0_0_0px_rgba(0,122,255,0)] hover:border-[var(--mote-border-strong)] dark:border-white/14'
                }`}
              >
                <MiniWindowThemePreview mode={mode} />
                <span
                  className={`text-[12px] leading-[16px] ${
                    selected ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium text-[var(--mote-muted)]'
                  }`}
                >
                  {label}
                </span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Section 2: Page width (inline subtitle, NO checkmark circle) */}
      <div className="space-y-[10px] px-[20px] py-[13px]">
        <div className="flex items-baseline gap-[8px]">
          <span className="text-[13.5px] font-medium text-[var(--mote-fg)]">Page width</span>
          <span className="text-[12px] text-[var(--mote-muted)]">Default for new notes</span>
        </div>
        <div className="grid grid-cols-3 gap-[14px]">
          {(
            [
              ['standard', 'Standard'],
              ['wide', 'Wide'],
              ['full', 'Full'],
            ] as const
          ).map(([w, label]) => {
            const selected = prefs.page_width === w;
            return (
              <button
                key={w}
                type="button"
                onClick={() => void updatePrefs({ page_width: w })}
                className={`flex flex-col items-center gap-[7px] rounded-[14px] border-[1.5px] p-[6px] transition-[scale,border-color,background-color,box-shadow] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-spring)] active:scale-[0.975] cursor-pointer ${
                  selected
                    ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] shadow-[0_0_0_2.5px_rgba(0,122,255,0.20)]'
                    : 'border-white/70 bg-[var(--mote-surface-subtle)] shadow-[0_0_0_0px_rgba(0,122,255,0)] hover:border-[var(--mote-border-strong)] dark:border-white/14'
                }`}
              >
                <MiniWindowWidthPreview width={w} />
                <span
                  className={`text-[12px] leading-[16px] ${
                    selected ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium text-[var(--mote-muted)]'
                  }`}
                >
                  {label}
                </span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Section 3: Text size */}
      <div className="flex flex-wrap items-center justify-between gap-[16px] px-[20px] py-[14px]">
        <div className="space-y-[3px]">
          <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Text size</div>
          <div className="text-[11.5px] text-[var(--mote-muted)]">
            Adjust interface controls and sidebar scale.
          </div>
        </div>
        <SegmentedGlassPill
          ariaLabel="Text size"
          surfaceClassName="border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)]"
          heightClass="h-[32px]"
          defaultButtonClass="px-[12px] text-[12px]"
          inactiveTextClass="font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
          value={prefs.ui_font_scale || 'default'}
          onChange={(sz) => void updatePrefs({ ui_font_scale: sz })}
          options={[
            { id: 'small', label: 'Small' },
            { id: 'default', label: 'Default' },
            { id: 'large', label: 'Large' },
          ]}
        />
      </div>
    </div>
  );
}

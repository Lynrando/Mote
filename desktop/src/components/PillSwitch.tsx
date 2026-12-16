import React from 'react';

export function PillSwitch({
  checked,
  onChange,
  ariaLabel,
  disabled = false,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  ariaLabel?: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      disabled={disabled}
      onClick={(e) => {
        e.stopPropagation();
        if (!disabled) onChange(!checked);
      }}
      className={`group relative inline-flex h-[18.4px] w-[32px] shrink-0 items-center rounded-full transition-[background-color,scale] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-fade)] active:scale-[0.96] ${
        disabled ? 'cursor-not-allowed opacity-45' : 'cursor-pointer'
      } ${checked ? 'bg-[var(--mote-accent)]' : 'bg-zinc-500/28 dark:bg-white/18'}`}
    >
      <span
        className={`inline-block h-[14.4px] w-[14.4px] rounded-full bg-white shadow-[0_1px_2.5px_rgba(0,0,0,0.28)] transition-[translate,width] duration-[260ms] ease-[var(--mote-ease-bounce)] ${
          checked
            ? 'translate-x-[15.6px] group-active:translate-x-[13.6px] group-active:w-[16.4px]'
            : 'translate-x-[2px] group-active:w-[16.4px]'
        }`}
      />
    </button>
  );
}

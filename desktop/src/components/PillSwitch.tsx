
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
      className={`group relative inline-flex h-[20px] w-[35px] shrink-0 items-center rounded-full transition-[background,box-shadow,scale] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-fade)] active:scale-[0.96] ${
        disabled ? 'cursor-not-allowed opacity-45' : 'cursor-pointer'
      } ${
        checked
          ? 'bg-gradient-to-b from-[#3398ff] to-[#0074f0] shadow-[inset_0_1px_0_rgba(255,255,255,0.38),inset_0_-0.5px_0_rgba(0,48,130,0.22),0_2px_8px_-1px_rgba(0,122,255,0.30)]'
          : 'bg-black/[0.09] shadow-[inset_0_1px_2px_rgba(15,28,56,0.14),inset_0_0_0_0.5px_rgba(15,28,56,0.08),0_1px_0_rgba(255,255,255,0.68)] dark:bg-white/[0.19] dark:shadow-[inset_0_1px_2px_rgba(0,0,0,0.38),inset_0_0_0_0.75px_rgba(255,255,255,0.16),0_1px_0_rgba(255,255,255,0.06)]'
      }`}
    >
      <span
        className={`inline-block h-[16px] w-[16px] rounded-full bg-gradient-to-b from-white to-[#f4f8ff] shadow-[0_1.5px_4px_rgba(12,24,48,0.26),0_0_0_0.5px_rgba(12,24,48,0.06),inset_0_1px_0_#ffffff] transition-[translate,width] duration-[260ms] ease-[var(--mote-ease-bounce)] ${
          checked
            ? 'translate-x-[17px] group-active:translate-x-[14.5px] group-active:w-[18.5px]'
            : 'translate-x-[2px] group-active:w-[18.5px]'
        }`}
      />
    </button>
  );
}

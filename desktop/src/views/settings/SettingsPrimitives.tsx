import React, { useState } from 'react';
import { Check, Copy, Eye, EyeOff } from 'lucide-react';

/* -------------------------------------------------------------------------- */
/* Reusable MyGo 0.1.1 Button, Password Field & Dev Snippet Primitives        */
/* -------------------------------------------------------------------------- */

export const BTN_OUTLINE_SM =
  'mote-glass-btn inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-full px-[14px] text-[12.5px] font-medium text-[var(--mote-fg)] disabled:opacity-45 cursor-pointer';

export const BTN_OUTLINE_XS =
  'mote-glass-btn inline-flex h-[26px] shrink-0 items-center justify-center gap-1 rounded-full px-[11px] text-[12px] font-medium text-[var(--mote-fg)] disabled:opacity-45 cursor-pointer';

export const BTN_PRIMARY_SM =
  'mote-glass-accent inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-full px-[14px] text-[12.5px] font-medium text-white disabled:opacity-45 cursor-pointer';

export const BTN_GHOST_SM =
  'inline-flex h-[30px] shrink-0 items-center justify-center gap-1.5 rounded-full px-[12px] text-[12.5px] font-medium text-[var(--mote-muted)] transition-[background-color,color,scale] duration-[var(--mote-dur-fast)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] active:scale-[0.965] disabled:opacity-45 cursor-pointer';

export const BTN_GHOST_XS =
  'inline-flex h-[24px] shrink-0 items-center justify-center gap-1 rounded-full px-[10px] text-[12px] font-medium text-[var(--mote-muted)] transition-[background-color,color,scale] duration-[var(--mote-dur-fast)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] active:scale-[0.965] disabled:opacity-45 cursor-pointer';

export function PasswordField({
  value,
  onChange,
  placeholder,
  autoFocus,
  inputRef,
  onEnter,
  invalid,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  autoFocus?: boolean;
  inputRef?: React.RefObject<HTMLInputElement | null>;
  onEnter?: () => void;
  invalid?: boolean;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <div
      className={`mote-field-pill relative flex h-[36px] w-full items-center ${
        invalid ? 'mote-field-invalid' : ''
      }`}
    >
      <input
        ref={inputRef}
        autoFocus={autoFocus}
        type={visible ? 'text' : 'password'}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && onEnter) {
            e.preventDefault();
            onEnter();
          }
        }}
        placeholder={placeholder}
        className="h-full min-w-0 flex-1 bg-transparent py-0 pr-[36px] pl-[14px] text-[12.5px] leading-none text-[var(--mote-fg)] placeholder:text-[var(--mote-placeholder)] outline-none"
      />
      <button
        type="button"
        tabIndex={-1}
        aria-label={visible ? 'Hide passphrase' : 'Show passphrase'}
        onClick={() => setVisible((v) => !v)}
        className="absolute right-[6px] inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        {visible ? <EyeOff className="h-[13.5px] w-[13.5px]" /> : <Eye className="h-[13.5px] w-[13.5px]" />}
      </button>
    </div>
  );
}

export function DevSnippetBox({
  label,
  code,
  onCopied,
}: {
  label: string;
  code: string;
  onCopied: () => void;
}) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="space-y-[5px]">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11.5px] font-medium text-[var(--mote-muted)]">{label}</span>
        <button
          type="button"
          onClick={async () => {
            await navigator.clipboard.writeText(code);
            setCopied(true);
            onCopied();
            window.setTimeout(() => setCopied(false), 1500);
          }}
          className={`${BTN_GHOST_XS} ${copied ? '!text-emerald-600 dark:!text-emerald-400' : ''}`}
        >
          {copied ? <Check key="check" className="mote-icon-pop h-3 w-3 text-emerald-500" /> : <Copy key="copy" className="h-3 w-3" />}
          <span>{copied ? 'Copied' : 'Copy'}</span>
        </button>
      </div>
      <pre className="mote-glass-well m-0 overflow-x-auto rounded-[14px] px-[12px] py-[9px] font-mono text-[11.5px] leading-[17px] text-[var(--mote-fg)] select-all">
        {code}
      </pre>
    </div>
  );
}

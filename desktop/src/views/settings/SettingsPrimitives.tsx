import React, { useState } from 'react';
import { Check, Copy, Eye, EyeOff } from 'lucide-react';

/* -------------------------------------------------------------------------- */
/* Reusable MyGo 0.1.1 Button, Password Field & Dev Snippet Primitives        */
/* -------------------------------------------------------------------------- */

export const BTN_OUTLINE_SM =
  'inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-[10px] border border-[var(--mote-border-strong)] bg-white/75 px-[10px] text-[13px] font-medium text-[var(--mote-fg)] shadow-[0_1px_2px_rgba(15,28,56,0.05)] transition-[background-color,border-color,box-shadow,scale] hover:bg-white dark:bg-white/[0.06] dark:hover:bg-white/[0.11] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

export const BTN_OUTLINE_XS =
  'inline-flex h-[24px] shrink-0 items-center justify-center gap-1 rounded-[8px] border border-[var(--mote-border-strong)] bg-white/75 px-[8px] text-[12px] font-medium text-[var(--mote-fg)] transition-[background-color,border-color,scale] hover:bg-white dark:bg-white/[0.06] dark:hover:bg-white/[0.11] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

export const BTN_PRIMARY_SM =
  'inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-[8px] bg-[#171717] px-[12px] text-[13px] font-medium text-[#fafafa] transition-[filter,scale,opacity] hover:brightness-115 dark:bg-[#e5e5e5] dark:text-[#171717] dark:hover:brightness-95 active:scale-[0.965] disabled:opacity-50 cursor-pointer';

export const BTN_GHOST_SM =
  'inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-[8px] px-[10px] text-[13px] font-medium text-[var(--mote-muted)] transition-[background-color,color,scale] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

export const BTN_GHOST_XS =
  'inline-flex h-[24px] shrink-0 items-center justify-center gap-1 rounded-[8px] px-[8px] text-[12px] font-medium text-[var(--mote-muted)] transition-[background-color,color,scale] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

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
      className={`mote-field relative flex h-[32px] w-full items-center rounded-[8px] ${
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
        className="h-full min-w-0 flex-1 bg-transparent pl-[10px] pr-[30px] text-[12.5px] text-[var(--mote-fg)] placeholder:text-[var(--mote-placeholder)] outline-none"
      />
      <button
        type="button"
        tabIndex={-1}
        aria-label={visible ? 'Hide passphrase' : 'Show passphrase'}
        onClick={() => setVisible((v) => !v)}
        className="absolute right-[5px] inline-flex h-[22px] w-[22px] items-center justify-center rounded-[6px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        {visible ? <EyeOff className="h-[13px] w-[13px]" /> : <Eye className="h-[13px] w-[13px]" />}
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
      <pre className="m-0 overflow-x-auto rounded-[12px] border-[0.75px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[12px] py-[9px] font-mono text-[11.5px] leading-[17px] text-[var(--mote-fg)] select-all">
        {code}
      </pre>
    </div>
  );
}

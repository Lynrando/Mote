import React, { useEffect, useRef, useState } from 'react';
import type { Editor } from '@tiptap/react';
import {
  Bold,
  Calendar,
  ChevronDown,
  ChevronUp,
  Code,
  Copy,
  Download,
  Eraser,
  EyeOff,
  FileCode2,
  Files,
  FolderInput,
  Focus,
  Highlighter,
  History,
  Home,
  Info,
  Italic,
  Link2,
  List,
  MessageSquare,
  MoreHorizontal,
  Palette,
  Printer,
  Search,
  Sigma,
  Strikethrough,
  Trash2,
  Underline as UnderlineIcon,
  Unlink,
  X,
} from 'lucide-react';
import type { FolderInfo, NoteDetail } from '../types/mote';
import type { FindOptions } from './extensions/findReplace';
import { FloatingPopover } from '../components/FloatingPopover';
import { Collapsible } from '../components/Collapsible';
import { modKey } from '../utils/format';

/* -------------------------------------------------------------------------- */
/* Find & Replace Floating Bar (backed by ProseMirror FindReplaceExtension)   */
/* -------------------------------------------------------------------------- */
export function FindReplaceBar({
  options,
  matchCount,
  regexError,
  showReplace,
  replaceQuery,
  topOffset = false,
  onChangeOptions,
  onChangeReplace,
  onToggleReplace,
  onPrev,
  onNext,
  onReplaceOne,
  onReplaceAll,
  onClose,
}: {
  options: FindOptions;
  matchCount: number;
  regexError: string | null;
  showReplace: boolean;
  replaceQuery: string;
  topOffset?: boolean;
  onChangeOptions: (patch: Partial<FindOptions>) => void;
  onChangeReplace: (v: string) => void;
  onToggleReplace: () => void;
  onPrev: () => void;
  onNext: () => void;
  onReplaceOne: () => void;
  onReplaceAll: () => void;
  onClose: () => void;
}) {
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    inputRef.current?.focus();
    inputRef.current?.select();
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose]);

  const counterText = !options.query
    ? ''
    : regexError
      ? 'Invalid regex'
      : matchCount === 0
        ? 'No results'
        : `${options.activeIndex + 1} / ${matchCount}`;

  return (
    <div className={`mote-glass mote-pop-in mote-no-print sticky z-30 mx-auto mb-3 max-w-xl rounded-[18px] px-3 py-2 ${topOffset ? 'top-[62px]' : 'top-2'}`}>
      <div className="flex flex-wrap items-center gap-1.5">
        <div className="mote-field-pill flex min-w-[160px] flex-1 items-center gap-1.5 px-2.5 py-1">
          <Search className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
          <input
            ref={inputRef}
            value={options.query}
            onChange={(e) => onChangeOptions({ query: e.target.value, activeIndex: 0 })}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                onClose();
              } else if (e.key === 'Enter') {
                e.preventDefault();
                if (e.shiftKey) onPrev();
                else onNext();
              }
            }}
            placeholder="Find in note…"
            className="min-w-0 flex-1 bg-transparent text-xs outline-none"
          />
        </div>

        {counterText && (
          <span
            className={`shrink-0 px-1 font-mono text-[11px] ${
              regexError || matchCount === 0 ? 'text-red-500' : 'text-[var(--mote-muted)]'
            }`}
          >
            {counterText}
          </span>
        )}

        {/* Match Case / Whole Word / Regex toggles */}
        <button
          type="button"
          title="Match Case"
          onClick={() => onChangeOptions({ caseSensitive: !options.caseSensitive, activeIndex: 0 })}
          className={`rounded px-1.5 py-0.5 font-mono text-[11px] font-semibold cursor-pointer ${
            options.caseSensitive
              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
              : 'text-[var(--mote-muted)] hover:bg-zinc-500/10'
          }`}
        >
          Aa
        </button>
        <button
          type="button"
          title="Whole Word"
          onClick={() => onChangeOptions({ wholeWord: !options.wholeWord, activeIndex: 0 })}
          className={`rounded px-1.5 py-0.5 font-mono text-[11px] font-semibold cursor-pointer ${
            options.wholeWord
              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
              : 'text-[var(--mote-muted)] hover:bg-zinc-500/10'
          }`}
        >
          Ab
        </button>
        <button
          type="button"
          title="Use Regular Expression"
          onClick={() => onChangeOptions({ useRegex: !options.useRegex, activeIndex: 0 })}
          className={`rounded px-1.5 py-0.5 font-mono text-[11px] font-semibold cursor-pointer ${
            options.useRegex
              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
              : 'text-[var(--mote-muted)] hover:bg-zinc-500/10'
          }`}
        >
          .*
        </button>

        <div className="mx-0.5 h-3.5 w-px bg-[var(--mote-border)]" />

        <button
          type="button"
          title="Previous match (⇧↵)"
          disabled={matchCount === 0}
          onClick={onPrev}
          className="rounded p-1 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] disabled:opacity-35 cursor-pointer"
        >
          <ChevronUp className="h-3.5 w-3.5" />
        </button>
        <button
          type="button"
          title="Next match (↵)"
          disabled={matchCount === 0}
          onClick={onNext}
          className="rounded p-1 text-[var(--mote-muted)] hover:bg-zinc-500/10 hover:text-[var(--mote-fg)] disabled:opacity-35 cursor-pointer"
        >
          <ChevronDown className="h-3.5 w-3.5" />
        </button>

        <button
          type="button"
          title={showReplace ? 'Hide replace row' : 'Show replace row'}
          onClick={onToggleReplace}
          className="rounded-full px-2 py-0.5 text-[11px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          {showReplace ? 'Hide' : 'Replace'}
        </button>
        <button
          type="button"
          aria-label="Close find bar"
          title="Close (Esc)"
          onClick={onClose}
          className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      </div>

      {regexError && (
        <div className="mt-1.5 truncate font-mono text-[11px] text-red-500">{regexError}</div>
      )}

      <Collapsible open={showReplace}>
        <div className="mt-2 flex items-center gap-1.5 border-t border-[var(--mote-border)]/70 pt-2">
          <div className="mote-field-pill flex min-w-[160px] flex-1 items-center gap-1.5 px-2.5 py-1">
            <span className="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center text-[11px] text-[var(--mote-muted)]">
              →
            </span>
            <input
              value={replaceQuery}
              onChange={(e) => onChangeReplace(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape') {
                  e.preventDefault();
                  onClose();
                } else if (e.key === 'Enter') {
                  e.preventDefault();
                  onReplaceOne();
                }
              }}
              placeholder="Replace with…"
              className="min-w-0 flex-1 bg-transparent text-xs text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/65"
            />
          </div>
          <button
            type="button"
            title="Replace current match (↵)"
            disabled={matchCount === 0}
            onClick={onReplaceOne}
            className="rounded-full px-2.5 py-1 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-35 cursor-pointer"
          >
            Replace
          </button>
          <button
            type="button"
            title="Replace all matches"
            disabled={matchCount === 0}
            onClick={onReplaceAll}
            className="rounded-full bg-[var(--mote-accent)] px-2.5 py-1 text-[11.5px] font-medium text-white hover:opacity-92 disabled:opacity-35 cursor-pointer"
          >
            Replace all
          </button>
        </div>
      </Collapsible>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Calm ⋯ Document Menu (visual page-width thumbnails, zero topbar dupes)     */
/* -------------------------------------------------------------------------- */
export function NoteDocumentMenu({
  note,
  noteWidth,
  isHomeNote,
  focusMode,
  tocOpen,
  hasHeadings = true,
  folders,
  onSetPageWidth,
  onToggleFocusMode,
  onToggleToc,
  onOpenFind,
  onOpenHistory,
  onDuplicate,
  onMoveToFolder,
  onSaveAsTemplate,
  onToggleHomeNote,
  onCopyDeepLink,
  onCopyMarkdown,
  onExportMD,
  onExportHTML,
  onExportPDF,
  onOpenInfo,
  onToggleHidden,
  onDelete,
}: {
  note: NoteDetail | null;
  noteWidth: 'standard' | 'wide' | 'full';
  isHomeNote: boolean;
  focusMode: boolean;
  tocOpen: boolean;
  hasHeadings?: boolean;
  folders: FolderInfo[];
  onSetPageWidth: (w: 'standard' | 'wide' | 'full') => void;
  onToggleFocusMode: () => void;
  onToggleToc: () => void;
  onOpenFind: () => void;
  onOpenHistory: () => void;
  onDuplicate: () => void;
  onMoveToFolder: (folderId: string | null) => void;
  onSaveAsTemplate: () => void;
  onToggleHomeNote: () => void;
  onCopyDeepLink: () => void;
  onCopyMarkdown: () => void;
  onExportMD: () => void;
  onExportHTML: () => void;
  onExportPDF: () => void;
  onOpenInfo: () => void;
  onToggleHidden: () => void;
  onDelete: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [moveOpen, setMoveOpen] = useState(false);

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (!next) setMoveOpen(false);
  };

  const runAndClose = (fn: () => void) => {
    setOpen(false);
    setMoveOpen(false);
    fn();
  };

  return (
    <FloatingPopover
      open={open}
      onOpenChange={handleOpenChange}
      placement="bottom-end"
      className="mote-glass max-h-[78vh] w-64 overflow-y-auto rounded-[18px] p-1.5 text-xs"
      trigger={({ ref, getReferenceProps }) => (
        <button
          ref={ref}
          type="button"
          aria-label="Document actions"
          title="More actions"
          {...getReferenceProps({
            onClick: () => handleOpenChange(!open),
          })}
          className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-full hover:bg-[var(--mote-wash-hover)] cursor-pointer ${
            open ? 'bg-[var(--mote-wash-active)]' : ''
          }`}
        >
          <MoreHorizontal className="h-4 w-4" />
        </button>
      )}
    >
          {/* Visual Page Width miniature preview cards (UX Principle 1) */}
          <div className="px-2 pt-1 pb-2">
            <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Page Width
            </div>
            <div className="grid grid-cols-3 gap-1.5">
              {(
                [
                  { id: 'standard', label: 'Standard', barW: 'w-5' },
                  { id: 'wide', label: 'Wide', barW: 'w-8' },
                  { id: 'full', label: 'Full', barW: 'w-11' },
                ] as const
              ).map((opt) => (
                <button
                  key={opt.id}
                  type="button"
                  onClick={() => onSetPageWidth(opt.id)}
                  className={`flex flex-col items-center gap-1 rounded-[10px] border px-1.5 py-2 cursor-pointer transition-[border-color,background-color,color,box-shadow,scale] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-spring)] ${
                    noteWidth === opt.id
                      ? 'border-[var(--mote-accent)]/50 bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] shadow-[0_0_0_2px_rgba(0,122,255,0.16)]'
                      : 'border-transparent bg-black/[0.025] shadow-[0_0_0_0px_rgba(0,122,255,0)] hover:bg-[var(--mote-wash-hover)] dark:bg-white/[0.035]'
                  }`}
                >
                  <span className="flex h-5 w-12 flex-col items-center justify-center gap-0.5 rounded border border-current/20 bg-white/40 dark:bg-white/[0.06]">
                    <span className={`h-0.5 rounded-full bg-current ${opt.barW}`} />
                    <span className={`h-0.5 rounded-full bg-current opacity-65 ${opt.barW}`} />
                  </span>
                  <span className="text-[10px] font-medium">{opt.label}</span>
                </button>
              ))}
            </div>
          </div>

          <div className="my-1 border-t border-[var(--mote-border)]" />

          <button
            type="button"
            onClick={() => runAndClose(onToggleFocusMode)}
            className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <span className="inline-flex items-center gap-2">
              <Focus className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              {focusMode ? 'Exit Focus Mode' : 'Focus Mode'}
            </span>
            <span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+.')}</span>
          </button>
          {hasHeadings && (
            <button
              type="button"
              onClick={() => runAndClose(onToggleToc)}
              className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <span className="inline-flex items-center gap-2">
                <List className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                {tocOpen ? 'Hide Outline' : 'Show Outline'}
              </span>
            </button>
          )}
          <button
            type="button"
            onClick={() => runAndClose(onOpenFind)}
            className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <span className="inline-flex items-center gap-2">
              <Search className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              Find & Replace
            </span>
            <span className="font-mono text-[10px] text-[var(--mote-muted)]">{modKey('CmdOrCtrl+F')}</span>
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onOpenHistory)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <History className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Version History
          </button>

          <div className="my-1 border-t border-[var(--mote-border)]" />

          <button
            type="button"
            onClick={() => runAndClose(onDuplicate)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Duplicate Note
          </button>

          <div>
            <button
              type="button"
              onClick={() => setMoveOpen((v) => !v)}
              className="flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
            >
              <span className="inline-flex items-center gap-2">
                <FolderInput className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                Move to Folder…
              </span>
              <span className="text-[10px] text-[var(--mote-muted)]">{moveOpen ? '▾' : '▸'}</span>
            </button>
            {moveOpen && (
              <div className="mt-0.5 ml-4 max-h-36 space-y-0.5 overflow-y-auto border-l border-[var(--mote-border)] pl-2">
                <button
                  type="button"
                  onClick={() => runAndClose(() => onMoveToFolder(null))}
                  className={`block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
                    !note?.folder_id ? 'font-semibold text-[var(--mote-accent)]' : ''
                  }`}
                >
                  Workspace Root
                </button>
                {folders.map((f) => (
                  <button
                    key={f.id}
                    type="button"
                    onClick={() => runAndClose(() => onMoveToFolder(f.id))}
                    className={`block w-full truncate rounded px-2 py-1 text-left text-[11px] hover:bg-[var(--mote-accent-soft)] cursor-pointer ${
                      note?.folder_id === f.id ? 'font-semibold text-[var(--mote-accent)]' : ''
                    }`}
                  >
                    {f.name}
                  </button>
                ))}
              </div>
            )}
          </div>

          <button
            type="button"
            onClick={() => runAndClose(onSaveAsTemplate)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Files className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Save as Template
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onToggleHomeNote)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Home className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            {isHomeNote ? 'Remove as Home Note' : 'Set as Home Note'}
          </button>

          <div className="my-1 border-t border-[var(--mote-border)]" />

          <button
            type="button"
            onClick={() => runAndClose(onCopyDeepLink)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Link2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Copy Deep Link
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onCopyMarkdown)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Copy Markdown
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onExportMD)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Download className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Export Markdown (.md)
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onExportHTML)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <FileCode2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Export HTML (.html)
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onExportPDF)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Printer className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Export PDF (.pdf)
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onOpenInfo)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <Info className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Document Info
          </button>

          <div className="my-1 border-t border-[var(--mote-border)]" />

          <button
            type="button"
            onClick={() => runAndClose(onToggleHidden)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 hover:bg-[var(--mote-accent-soft)] cursor-pointer"
          >
            <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            {note?.hidden_at ? 'Unhide Note' : 'Move to Hidden Space'}
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onDelete)}
            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
          >
            <Trash2 className="h-3.5 w-3.5" />
            Move to Trash
          </button>
    </FloatingPopover>
  );
}

/* -------------------------------------------------------------------------- */
/* Document Info Modal                                                        */
/* -------------------------------------------------------------------------- */
export function DocumentInfoModal({
  note,
  plainText,
  blockCount,
  onClose,
}: {
  note: NoteDetail;
  plainText: string;
  blockCount: number;
  onClose: () => void;
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose]);

  const trimmed = plainText.trim();
  const cjkChars = (trimmed.match(/[\u4e00-\u9fff\u3040-\u30ff]/g) || []).length;
  const latinWords = trimmed
    .replace(/[\u4e00-\u9fff\u3040-\u30ff]/g, ' ')
    .split(/\s+/)
    .filter(Boolean).length;
  const words = cjkChars + latinWords;
  const chars = plainText.length;
  const mins = Math.max(1, Math.ceil(words / 220));

  const fmtDate = (ts: number) => {
    if (!ts) return '—';
    const ms = ts > 1e12 ? ts : ts * 1000;
    return new Date(ms).toLocaleString();
  };

  return (
    <div className="mote-scrim mote-fade-in fixed inset-0 z-[75] flex items-center justify-center p-4" onClick={onClose}>
      <div
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-sheet-in w-full max-w-[520px] rounded-[26px] p-6"
      >
        <div className="mb-5 flex items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="text-[16px] font-semibold text-[var(--mote-fg)]">Document Info</h2>
            <p className="mt-0.5 truncate text-[12.5px] text-[var(--mote-muted)]">{note.title || 'Untitled'}</p>
          </div>
          <button
            type="button"
            aria-label="Close document info"
            onClick={onClose}
            className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="space-y-4">
          <div>
            <div className="mb-2 text-[11px] font-semibold text-[var(--mote-muted)]">Overview</div>
            <div className="grid grid-cols-2 gap-2">
              <div className="flex h-[44px] flex-col justify-center rounded-[12px] bg-[var(--mote-surface-subtle)] px-3">
                <span className="text-[10.5px] text-[var(--mote-muted)]">Created</span>
                <span className="truncate text-[12px] font-medium text-[var(--mote-fg)]">{fmtDate(note.created_at)}</span>
              </div>
              <div className="flex h-[44px] flex-col justify-center rounded-[12px] bg-[var(--mote-surface-subtle)] px-3">
                <span className="text-[10.5px] text-[var(--mote-muted)]">Last edited</span>
                <span className="truncate text-[12px] font-medium text-[var(--mote-fg)]">{fmtDate(note.updated_at)}</span>
              </div>
            </div>
          </div>

          <div>
            <div className="mb-2 text-[11px] font-semibold text-[var(--mote-muted)]">Statistics</div>
            <div className="grid grid-cols-2 gap-2">
              <div className="flex h-[48px] items-center justify-between rounded-[12px] bg-[var(--mote-surface-subtle)] px-3">
                <span className="text-[12px] text-[var(--mote-muted)]">Words</span>
                <span className="text-[18px] font-semibold tabular-nums text-[var(--mote-fg)]">{words.toLocaleString()}</span>
              </div>
              <div className="flex h-[48px] items-center justify-between rounded-[12px] bg-[var(--mote-surface-subtle)] px-3">
                <span className="text-[12px] text-[var(--mote-muted)]">Characters</span>
                <span className="text-[18px] font-semibold tabular-nums text-[var(--mote-fg)]">{chars.toLocaleString()}</span>
              </div>
              <div className="flex h-[48px] items-center justify-between rounded-[12px] bg-[var(--mote-surface-subtle)] px-3">
                <span className="text-[12px] text-[var(--mote-muted)]">Blocks</span>
                <span className="text-[18px] font-semibold tabular-nums text-[var(--mote-fg)]">{blockCount}</span>
              </div>
              <div className="flex h-[48px] items-center justify-between rounded-[12px] bg-[var(--mote-surface-subtle)] px-3">
                <span className="text-[12px] text-[var(--mote-muted)]">Reading time</span>
                <span className="text-[15px] font-semibold tabular-nums text-[var(--mote-fg)]">~{mins} min</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Bubble Formatting Toolbar (Turn Into, Link, Inline Math, Colors, Comment)  */
/* -------------------------------------------------------------------------- */
const TEXT_COLORS = [
  { label: 'Default', color: '' },
  { label: 'Gray', color: '#64748b' },
  { label: 'Red', color: '#dc2626' },
  { label: 'Amber', color: '#d97706' },
  { label: 'Green', color: '#16a34a' },
  { label: 'Blue', color: '#2563eb' },
  { label: 'Purple', color: '#9333ea' },
];

const HIGHLIGHT_COLORS = [
  { label: 'None', color: '' },
  { label: 'Yellow', color: '#fef08a' },
  { label: 'Green', color: '#bbf7d0' },
  { label: 'Blue', color: '#bfdbfe' },
  { label: 'Pink', color: '#fbcfe8' },
  { label: 'Purple', color: '#e9d5ff' },
  { label: 'Orange', color: '#fed7aa' },
];

export function BubbleFormattingToolbar({
  editor,
  position,
  linkOpen,
  onSetLinkOpen,
  onCommentSelection,
}: {
  editor: Editor;
  position: { top: number; left: number };
  linkOpen: boolean;
  onSetLinkOpen: (v: boolean) => void;
  onCommentSelection: () => void;
}) {
  const [turnOpen, setTurnOpen] = useState(false);
  const [colorOpen, setColorOpen] = useState(false);
  const [linkDraft, setLinkDraft] = useState('');

  useEffect(() => {
    if (linkOpen) {
      setLinkDraft(String(editor.getAttributes('link').href || ''));
      setTurnOpen(false);
      setColorOpen(false);
    }
  }, [editor, linkOpen]);

  const applyLink = () => {
    const trimmed = linkDraft.trim();
    if (!trimmed) {
      editor.chain().focus().unsetLink().run();
    } else {
      const href = /^https?:\/\/|^mote:\/\/|^mailto:/i.test(trimmed) ? trimmed : `https://${trimmed}`;
      editor.chain().focus().extendMarkRange('link').setLink({ href }).run();
    }
    onSetLinkOpen(false);
  };

  const currentBlockLabel = editor.isActive('heading', { level: 1 })
    ? 'H1'
    : editor.isActive('heading', { level: 2 })
      ? 'H2'
      : editor.isActive('heading', { level: 3 })
        ? 'H3'
        : editor.isActive('bulletList')
          ? 'Bullet'
          : editor.isActive('orderedList')
            ? 'Numbered'
            : editor.isActive('taskList')
              ? 'Task'
              : editor.isActive('blockquote')
                ? 'Quote'
                : 'Text';

  return (
    <div
      style={{
        top: Math.max(52, position.top),
        left: Math.max(16, Math.min(window.innerWidth - 460, position.left)),
      }}
      onMouseDown={(e) => {
        if ((e.target as HTMLElement).tagName !== 'INPUT') e.preventDefault();
      }}
      className="mote-glass mote-pop-in mote-no-print fixed z-40 flex h-[40px] items-center gap-0.5 rounded-[18px] px-1.5"
    >
      {linkOpen ? (
        /* In-place unified Link bar (morphs seamlessly inside the bubble pill — zero dangling second popover) */
        <div className="mote-fade-in flex items-center gap-1.5 px-0.5">
          <div className="mote-field-pill flex h-[28px] items-center gap-1.5 px-2.5">
            <Link2 className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
            <input
              autoFocus
              value={linkDraft}
              onChange={(e) => setLinkDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  applyLink();
                } else if (e.key === 'Escape') {
                  e.preventDefault();
                  e.stopPropagation();
                  onSetLinkOpen(false);
                }
              }}
              placeholder="https://…"
              className="w-48 bg-transparent text-xs text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/65"
            />
          </div>
          <button
            type="button"
            title="Apply link (↵)"
            onClick={applyLink}
            className="inline-flex h-[24px] items-center rounded-full bg-[var(--mote-accent)] px-2.5 text-[11.5px] font-medium text-white hover:opacity-92 cursor-pointer"
          >
            Apply
          </button>
          {editor.isActive('link') && (
            <button
              type="button"
              title="Remove link"
              onClick={() => {
                editor.chain().focus().unsetLink().run();
                onSetLinkOpen(false);
              }}
              className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-red-500 hover:bg-red-500/10 cursor-pointer"
            >
              <Unlink className="h-3.5 w-3.5" />
            </button>
          )}
          <button
            type="button"
            title="Cancel (Esc)"
            aria-label="Cancel link edit"
            onClick={() => onSetLinkOpen(false)}
            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      ) : (
        <>
          {/* Turn into dropdown */}
          <div className="relative">
            <button
              type="button"
              onClick={() => {
                setTurnOpen((v) => !v);
                setColorOpen(false);
                onSetLinkOpen(false);
              }}
              className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium hover:bg-zinc-500/10 cursor-pointer"
            >
              {currentBlockLabel}
              <ChevronDown className="h-3 w-3 opacity-70" />
            </button>
            {turnOpen && (
              <div className="mote-glass-popover mote-pop-in absolute left-0 top-full z-50 mt-1.5 w-36 rounded-[14px] p-1 text-xs">
                {(
                  [
                    ['Text', () => editor.chain().focus().setParagraph().run()],
                    ['Heading 1', () => editor.chain().focus().setHeading({ level: 1 }).run()],
                    ['Heading 2', () => editor.chain().focus().setHeading({ level: 2 }).run()],
                    ['Heading 3', () => editor.chain().focus().setHeading({ level: 3 }).run()],
                    ['Bullet List', () => editor.chain().focus().toggleBulletList().run()],
                    ['Numbered List', () => editor.chain().focus().toggleOrderedList().run()],
                    ['Task List', () => editor.chain().focus().toggleTaskList().run()],
                    ['Blockquote', () => editor.chain().focus().toggleBlockquote().run()],
                    ['Code Block', () => editor.chain().focus().setCodeBlock().run()],
                  ] as const
                ).map(([label, fn]) => (
                  <button
                    key={label}
                    type="button"
                    onClick={() => {
                      fn();
                      setTurnOpen(false);
                    }}
                    className="block w-full rounded-lg px-2 py-1 text-left hover:bg-[var(--mote-accent-soft)] cursor-pointer"
                  >
                    {label}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="mx-0.5 h-4 w-px bg-[var(--mote-border)]" />

          <button
            type="button"
            title={`Bold (${modKey('CmdOrCtrl+B')})`}
            onClick={() => editor.chain().focus().toggleBold().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('bold') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Bold className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title={`Italic (${modKey('CmdOrCtrl+I')})`}
            onClick={() => editor.chain().focus().toggleItalic().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('italic') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Italic className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Underline (⌘U)"
            onClick={() => editor.chain().focus().toggleUnderline().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('underline') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <UnderlineIcon className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Strikethrough"
            onClick={() => editor.chain().focus().toggleStrike().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('strike') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Strikethrough className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Inline Code"
            onClick={() => editor.chain().focus().toggleCode().run()}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('code') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Code className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Inline Equation (⌘⇧E)"
            onClick={() => {
              const { from, to } = editor.state.selection;
              const selected = editor.state.doc.textBetween(from, to, ' ').trim();
              editor.chain().focus().deleteRange({ from, to }).insertContent({ type: 'inlineMath', attrs: { latex: selected } }).run();
            }}
            className="rounded-lg p-1.5 hover:bg-zinc-500/10 cursor-pointer"
          >
            <Sigma className="h-3.5 w-3.5" />
          </button>

          {/* Link trigger (morphs bubble pill in place when opened) */}
          <button
            type="button"
            title="Link (⌘K)"
            onClick={() => onSetLinkOpen(true)}
            className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('link') ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
          >
            <Link2 className="h-3.5 w-3.5" />
          </button>

          {/* Text & Highlight Color Swatches */}
          <div className="relative">
            <button
              type="button"
              title="Text & Highlight color"
              onClick={() => {
                setColorOpen((v) => !v);
                setTurnOpen(false);
                onSetLinkOpen(false);
              }}
              className={`rounded-lg p-1.5 cursor-pointer ${editor.isActive('highlight') || colorOpen ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'hover:bg-zinc-500/10'}`}
            >
              <Palette className="h-3.5 w-3.5" />
            </button>
            {colorOpen && (
              <div className="mote-glass-popover mote-pop-in absolute right-0 top-full z-50 mt-1.5 w-48 rounded-[16px] p-2.5 text-xs">
                <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                  Text Color
                </div>
                <div className="flex items-center gap-1.5">
                  {TEXT_COLORS.map((c) => (
                    <button
                      key={c.label}
                      type="button"
                      title={c.label}
                      onClick={() => {
                        if (c.color) editor.chain().focus().setColor(c.color).run();
                        else editor.chain().focus().unsetColor().run();
                        setColorOpen(false);
                      }}
                      style={{ color: c.color || 'var(--mote-fg)' }}
                      className="flex h-5 w-5 items-center justify-center rounded border border-[var(--mote-border)] font-semibold hover:scale-110 cursor-pointer"
                    >
                      A
                    </button>
                  ))}
                </div>
                <div className="mt-2.5 mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
                  Highlight
                </div>
                <div className="flex items-center gap-1.5">
                  {HIGHLIGHT_COLORS.map((c) => (
                    <button
                      key={c.label}
                      type="button"
                      title={c.label}
                      onClick={() => {
                        if (c.color) editor.chain().focus().setHighlight({ color: c.color }).run();
                        else editor.chain().focus().unsetHighlight().run();
                        setColorOpen(false);
                      }}
                      style={{ background: c.color || 'transparent' }}
                      className="flex h-5 w-5 items-center justify-center rounded border border-[var(--mote-border-strong)] hover:scale-110 cursor-pointer"
                    >
                      {!c.color && <Highlighter className="h-3 w-3 text-[var(--mote-muted)]" />}
                    </button>
                  ))}
                </div>
              </div>
            )}
          </div>

          <button
            type="button"
            title="Clear formatting"
            onClick={() => editor.chain().focus().unsetAllMarks().run()}
            className="rounded-lg p-1.5 hover:bg-zinc-500/10 cursor-pointer"
          >
            <Eraser className="h-3.5 w-3.5" />
          </button>

          <div className="mx-0.5 h-4 w-px bg-[var(--mote-border)]" />

          <button
            type="button"
            title="Comment on selection (⌘⇧M)"
            onClick={onCommentSelection}
            className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--mote-amber)] hover:bg-[var(--mote-amber-soft)] cursor-pointer"
          >
            <MessageSquare className="h-3.5 w-3.5" />
            Comment
          </button>
        </>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* @ Date Mention Popup (@Today / @Now / @Tomorrow / @Yesterday)              */
/* -------------------------------------------------------------------------- */
export interface DateMentionOption {
  id: string;
  label: string;
  resolved: string;
}

export function buildDateMentionOptions(): DateMentionOption[] {
  const now = new Date();
  const pad = (n: number) => String(n).padStart(2, '0');
  const fmtDate = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  const fmtNow = (d: Date) => `${fmtDate(d)} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const tomorrow = new Date(now);
  tomorrow.setDate(now.getDate() + 1);
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  return [
    { id: 'today', label: 'Today', resolved: fmtDate(now) },
    { id: 'now', label: 'Now', resolved: fmtNow(now) },
    { id: 'tomorrow', label: 'Tomorrow', resolved: fmtDate(tomorrow) },
    { id: 'yesterday', label: 'Yesterday', resolved: fmtDate(yesterday) },
  ];
}

export function DateMentionPopup({
  query,
  position,
  onSelect,
  onClose,
}: {
  query: string;
  position: { top: number; left: number };
  onSelect: (opt: DateMentionOption) => void;
  onClose: () => void;
}) {
  const options = buildDateMentionOptions();
  const q = query.trim().toLowerCase();
  const filtered = q
    ? options.filter((o) => o.label.toLowerCase().includes(q) || o.id.includes(q))
    : options;
  const [sel, setSel] = useState(0);

  useEffect(() => {
    setSel(0);
  }, [q]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setSel((i) => (filtered.length ? (i + 1) % filtered.length : 0));
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setSel((i) => (filtered.length ? (i - 1 + filtered.length) % filtered.length : 0));
      } else if (e.key === 'Enter' && filtered[sel]) {
        e.preventDefault();
        onSelect(filtered[sel]);
      } else if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [filtered, onClose, onSelect, sel]);

  if (filtered.length === 0) return null;

  return (
    <div
      style={{
        top: Math.max(52, Math.min(position.top, window.innerHeight - 220)),
        left: Math.max(12, Math.min(position.left, window.innerWidth - 250)),
      }}
      className="mote-glass mote-pop-in fixed z-50 w-56 rounded-[18px] p-1.5 shadow-xl"
    >
      <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
        Date Mention
      </div>
      {filtered.map((opt, idx) => (
        <button
          key={opt.id}
          type="button"
          onMouseEnter={() => setSel(idx)}
          onMouseDown={(e) => {
            e.preventDefault();
            onSelect(opt);
          }}
          className={`flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-xs cursor-pointer ${
            idx === sel ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] font-medium' : 'hover:bg-zinc-500/10'
          }`}
        >
          <span className="inline-flex items-center gap-1.5">
            <Calendar className="h-3.5 w-3.5 opacity-75" />
            @{opt.label}
          </span>
          <span className="font-mono text-[11px] text-[var(--mote-muted)]">{opt.resolved}</span>
        </button>
      ))}
    </div>
  );
}

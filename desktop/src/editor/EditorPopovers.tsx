import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type SetStateAction } from 'react';
import type { Editor } from '@tiptap/react';
import {
  Bold,
  Calendar,
  Check,
  ChevronDown,
  ChevronUp,
  Code,
  Copy,
  Download,
  Eraser,
  ExternalLink,
  EyeOff,
  FileCode2,
  FilePlus2,
  Files,
  FileText,
  FolderInput,
  Focus,
  Globe,
  Highlighter,
  History,
  Home,
  Info,
  Italic,
  Layers,
  Link2,
  List,
  Mail,
  MessageSquare,
  MoreHorizontal,
  Palette,
  Pencil,
  Printer,
  Search,
  Share2,
  Sigma,
  Strikethrough,
  Trash2,
  Underline as UnderlineIcon,
  Unlink,
  X,
} from 'lucide-react';
import type { MoteApiClient } from '../api/client';
import type { Database, FolderInfo, NoteDetail, NoteSummary } from '../types/mote';
import {
  formatLinkPreviewLabel,
  normalizeEditorLinkHref,
  openEditorLinkHref,
  resolveActiveLinkRange,
  safeEditorCoordsAtPos,
} from './editorCore';
import type { FindOptions } from './extensions/findReplace';
import { FloatingPopover } from '../components/FloatingPopover';
import { Collapsible } from '../components/Collapsible';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';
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
    <div
      data-testid="find-replace-bar"
      className={`mote-glass mote-pop-in mote-no-print z-30 rounded-[22px] px-3 py-2.5 ${
        topOffset
          ? 'fixed top-[60px] right-[20px] w-[min(528px,calc(100vw-32px))]'
          : 'sticky top-2 ml-auto mb-3 w-[min(528px,100%)]'
      }`}
    >
      <div className="flex items-center gap-1.5">
        <div className="mote-field-pill flex h-[28px] min-w-[160px] flex-1 items-center gap-1.5 px-2.5">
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
            className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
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
          className={`inline-flex h-[24px] items-center rounded-full px-2 font-mono text-[11px] font-semibold cursor-pointer ${
            options.caseSensitive
              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
              : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
          }`}
        >
          Aa
        </button>
        <button
          type="button"
          title="Whole Word"
          onClick={() => onChangeOptions({ wholeWord: !options.wholeWord, activeIndex: 0 })}
          className={`inline-flex h-[24px] items-center rounded-full px-2 font-mono text-[11px] font-semibold cursor-pointer ${
            options.wholeWord
              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
              : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
          }`}
        >
          Ab
        </button>
        <button
          type="button"
          title="Use Regular Expression"
          onClick={() => onChangeOptions({ useRegex: !options.useRegex, activeIndex: 0 })}
          className={`inline-flex h-[24px] items-center rounded-full px-2 font-mono text-[11px] font-semibold cursor-pointer ${
            options.useRegex
              ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
              : 'text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)]'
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
          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] disabled:opacity-35 cursor-pointer"
        >
          <ChevronUp className="h-3.5 w-3.5" />
        </button>
        <button
          type="button"
          title="Next match (↵)"
          disabled={matchCount === 0}
          onClick={onNext}
          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] disabled:opacity-35 cursor-pointer"
        >
          <ChevronDown className="h-3.5 w-3.5" />
        </button>

        <button
          type="button"
          title={showReplace ? 'Hide replace row' : 'Show replace row'}
          onClick={onToggleReplace}
          className="inline-flex h-[24px] items-center rounded-full px-2.5 text-[11px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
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

      <Collapsible open={showReplace} durationMs={200} className="-mx-2.5 -mb-2">
        <div className="mt-2 px-2.5 pb-2">
          <div className="flex items-center gap-1.5 border-t border-[var(--mote-border)]/70 pt-2">
            <div className="mote-field-pill flex h-[28px] min-w-[160px] flex-1 items-center gap-1.5 px-2.5">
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
                className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
              />
            </div>
            <button
              type="button"
              title="Replace current match (↵)"
              disabled={matchCount === 0}
              onClick={onReplaceOne}
              className="mote-glass-btn inline-flex h-[26px] items-center rounded-full px-3 text-[11.5px] font-medium disabled:opacity-35 cursor-pointer"
            >
              Replace
            </button>
            <button
              type="button"
              title="Replace all matches"
              disabled={matchCount === 0}
              onClick={onReplaceAll}
              className="mote-glass-accent inline-flex h-[26px] items-center rounded-full px-3 text-[11.5px] font-medium disabled:opacity-35 cursor-pointer"
            >
              Replace all
            </button>
          </div>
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
  onOpenGraph,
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
  onOpenGraph?: (split: boolean) => void;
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
                  className={`flex flex-col items-center gap-1 rounded-[10px] px-1.5 py-2 cursor-pointer transition-[border-color,background-color,color,box-shadow,scale] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-spring)] ${
                    noteWidth === opt.id
                      ? 'border border-[var(--mote-accent)]/50 bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] shadow-[inset_0_1px_0_rgba(255,255,255,0.45),0_2px_8px_-2px_rgba(0,122,255,0.20)]'
                      : 'mote-glass-well text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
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
            className="mote-glass-menu-item flex w-full items-center justify-between px-2.5 py-1.5 cursor-pointer"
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
              className="mote-glass-menu-item flex w-full items-center justify-between px-2.5 py-1.5 cursor-pointer"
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
            className="mote-glass-menu-item flex w-full items-center justify-between px-2.5 py-1.5 cursor-pointer"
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
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <History className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Version History
          </button>

          <div className="my-1 border-t border-[var(--mote-border)]" />

          <button
            type="button"
            onClick={() => runAndClose(onDuplicate)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Duplicate Note
          </button>

          <div>
            <button
              type="button"
              onClick={() => setMoveOpen((v) => !v)}
              className="mote-glass-menu-item flex w-full items-center justify-between px-2.5 py-1.5 cursor-pointer"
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
                  className={`mote-glass-menu-item block w-full truncate px-2 py-1 text-left text-[11px] cursor-pointer ${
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
                    className={`mote-glass-menu-item block w-full truncate px-2 py-1 text-left text-[11px] cursor-pointer ${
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
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Files className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Save as Template
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onToggleHomeNote)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Home className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            {isHomeNote ? 'Remove as Home Note' : 'Set as Home Note'}
          </button>

          <div className="my-1 border-t border-[var(--mote-border)]" />

          <button
            type="button"
            onClick={() => runAndClose(onCopyDeepLink)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Link2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Copy Deep Link
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onCopyMarkdown)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Copy className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Copy Markdown
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onExportMD)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Download className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Export Markdown (.md)
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onExportHTML)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <FileCode2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Export HTML (.html)
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onExportPDF)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Printer className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Export PDF (.pdf)
          </button>
          {onOpenGraph && (
            <button
              type="button"
              onClick={(e) => runAndClose(() => onOpenGraph(e.metaKey || e.ctrlKey))}
              className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
            >
              <Share2 className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
              Local Graph
            </button>
          )}
          <button
            type="button"
            onClick={() => runAndClose(onOpenInfo)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <Info className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            Document Info
          </button>

          <div className="my-1 border-t border-[var(--mote-border)]" />

          <button
            type="button"
            onClick={() => runAndClose(onToggleHidden)}
            className="mote-glass-menu-item flex w-full items-center gap-2 px-2.5 py-1.5 cursor-pointer"
          >
            <EyeOff className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
            {note?.hidden_at ? 'Unhide Note' : 'Move to Hidden Space'}
          </button>
          <button
            type="button"
            onClick={() => runAndClose(onDelete)}
            className="flex w-full items-center gap-2 rounded-[11px] px-2.5 py-1.5 text-red-500 hover:bg-red-500/10 cursor-pointer"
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
        className="mote-glass-sheet mote-sheet-in w-full max-w-[520px] rounded-[24px] p-6"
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
              <div className="mote-glass-well flex h-[46px] flex-col justify-center rounded-[14px] px-3.5">
                <span className="text-[10.5px] text-[var(--mote-muted)]">Created</span>
                <span className="truncate text-[12px] font-medium text-[var(--mote-fg)]">{fmtDate(note.created_at)}</span>
              </div>
              <div className="mote-glass-well flex h-[46px] flex-col justify-center rounded-[14px] px-3.5">
                <span className="text-[10.5px] text-[var(--mote-muted)]">Last edited</span>
                <span className="truncate text-[12px] font-medium text-[var(--mote-fg)]">{fmtDate(note.updated_at)}</span>
              </div>
            </div>
          </div>

          <div>
            <div className="mb-2 text-[11px] font-semibold text-[var(--mote-muted)]">Statistics</div>
            <div className="grid grid-cols-2 gap-2">
              <div className="mote-glass-well flex h-[50px] items-center justify-between rounded-[14px] px-3.5">
                <span className="text-[12px] text-[var(--mote-muted)]">Words</span>
                <span className="text-[18px] font-semibold tabular-nums text-[var(--mote-fg)]">{words.toLocaleString()}</span>
              </div>
              <div className="mote-glass-well flex h-[50px] items-center justify-between rounded-[14px] px-3.5">
                <span className="text-[12px] text-[var(--mote-muted)]">Characters</span>
                <span className="text-[18px] font-semibold tabular-nums text-[var(--mote-fg)]">{chars.toLocaleString()}</span>
              </div>
              <div className="mote-glass-well flex h-[50px] items-center justify-between rounded-[14px] px-3.5">
                <span className="text-[12px] text-[var(--mote-muted)]">Blocks</span>
                <span className="text-[18px] font-semibold tabular-nums text-[var(--mote-fg)]">{blockCount}</span>
              </div>
              <div className="mote-glass-well flex h-[50px] items-center justify-between rounded-[14px] px-3.5">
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
  onCommentSelection?: () => void;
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
              className="h-full w-48 bg-transparent p-0 text-[12px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
            />
          </div>
          <button
            type="button"
            title="Apply link (↵)"
            onClick={applyLink}
            className="mote-glass-accent inline-flex h-[26px] items-center rounded-full px-3 text-[11.5px] font-medium cursor-pointer"
          >
            Apply
          </button>
          {linkDraft.trim() && (
            <button
              type="button"
              title="Open link in browser"
              aria-label="Open link in browser"
              onClick={() => openEditorLinkHref(linkDraft)}
              className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <ExternalLink className="h-3.5 w-3.5" />
            </button>
          )}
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

          {onCommentSelection && (
            <>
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
          data-active={idx === sel ? 'true' : undefined}
          onMouseEnter={() => setSel(idx)}
          onMouseDown={(e) => {
            e.preventDefault();
            onSelect(opt);
          }}
          className={`mote-glass-menu-item flex w-full items-center justify-between px-2.5 py-1.5 text-xs cursor-pointer ${
            idx === sel ? 'font-medium text-[var(--mote-accent)]' : ''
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

/* -------------------------------------------------------------------------- */
/* [[Wikilink]] / ![[Embed]] Autocomplete Controller + Suggestion Popup       */
/* -------------------------------------------------------------------------- */
export interface WikiTriggerState {
  query: string;
  pos: { top: number; left: number };
  from: number;
  embed: boolean;
}

export interface WikilinkAutocompleteController {
  wikiState: WikiTriggerState | null;
  parsedQuery: { notePart: string; headingPart: string };
  candidates: NoteSummary[];
  canCreateTarget: boolean;
  totalRows: number;
  selectedIndex: number;
  setSelectedIndex: Dispatch<SetStateAction<number>>;
  insertWikilink: (targetId: string, label: string, targetHeading?: string) => void;
  createAndLink: () => Promise<void>;
}

export function useWikilinkAutocomplete({
  editor,
  wikiState,
  setWikiState,
  notes,
  excludeNoteId,
  api,
  refreshWorkspace,
  onToast,
  enabled = true,
}: {
  editor: Editor | null;
  wikiState: WikiTriggerState | null;
  setWikiState: Dispatch<SetStateAction<WikiTriggerState | null>>;
  notes: readonly NoteSummary[];
  excludeNoteId?: string;
  api: MoteApiClient;
  refreshWorkspace?: () => Promise<unknown>;
  onToast?: (toast: { kind: 'error' | 'success'; message: string }) => void;
  enabled?: boolean;
}): WikilinkAutocompleteController {
  const [selectedIndex, setSelectedIndex] = useState(0);

  const parsedQuery = useMemo(() => {
    if (!wikiState) return { notePart: '', headingPart: '' };
    const hashIdx = wikiState.query.indexOf('#');
    if (hashIdx >= 0) {
      return {
        notePart: wikiState.query.slice(0, hashIdx).trim(),
        headingPart: wikiState.query.slice(hashIdx + 1).trim(),
      };
    }
    return { notePart: wikiState.query.trim(), headingPart: '' };
  }, [wikiState]);

  const candidates = useMemo(() => {
    if (!wikiState) return [];
    const q = parsedQuery.notePart.toLowerCase();
    return notes
      .filter(
        (n) =>
          !n.deleted_at &&
          !n.effective_hidden &&
          (!excludeNoteId || n.id !== excludeNoteId) &&
          (!q || (n.title || '').toLowerCase().includes(q)),
      )
      .slice(0, 8);
  }, [excludeNoteId, notes, parsedQuery.notePart, wikiState]);

  const canCreateTarget = Boolean(
    wikiState &&
      parsedQuery.notePart.length > 0 &&
      !candidates.some((n) => (n.title || '').toLowerCase() === parsedQuery.notePart.toLowerCase()),
  );
  const totalRows = candidates.length + (canCreateTarget ? 1 : 0);

  useEffect(() => {
    setSelectedIndex(0);
  }, [wikiState?.query, totalRows]);

  const insertWikilink = useCallback(
    (targetId: string, label: string, targetHeading = '') => {
      if (!editor || !wikiState) return;
      const { from } = editor.state.selection;
      if (wikiState.embed) {
        editor
          .chain()
          .focus()
          .deleteRange({ from: wikiState.from, to: from })
          .insertContent({
            type: 'moteEmbed',
            attrs: { target: label, targetId, heading: targetHeading },
          })
          .run();
      } else {
        editor
          .chain()
          .focus()
          .deleteRange({ from: wikiState.from, to: from })
          .insertContent({
            type: 'noteLink',
            attrs: { targetId, label, rawTarget: label, heading: targetHeading, trigger: 'wikilink' },
          })
          .insertContent(' ')
          .run();
      }
      setWikiState(null);
    },
    [editor, setWikiState, wikiState],
  );

  const createAndLink = useCallback(async () => {
    const newTitle = parsedQuery.notePart;
    if (!newTitle || typeof api.createNote !== 'function') return;
    try {
      const created = await api.createNote({ title: newTitle });
      if (refreshWorkspace) await refreshWorkspace();
      insertWikilink(created.id, created.title || newTitle, parsedQuery.headingPart);
      onToast?.({ kind: 'success', message: `Created and linked “${created.title || newTitle}”` });
    } catch (err) {
      onToast?.({ kind: 'error', message: `Create note failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  }, [api, insertWikilink, onToast, parsedQuery.headingPart, parsedQuery.notePart, refreshWorkspace]);

  useEffect(() => {
    if (!enabled || !wikiState || totalRows === 0) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setSelectedIndex((i) => (i + 1) % totalRows);
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setSelectedIndex((i) => (i - 1 + totalRows) % totalRows);
      } else if (e.key === 'Enter') {
        e.preventDefault();
        if (selectedIndex < candidates.length) {
          const chosen = candidates[selectedIndex];
          if (chosen) insertWikilink(chosen.id, chosen.title || 'Untitled', parsedQuery.headingPart);
        } else if (canCreateTarget) {
          void createAndLink();
        }
      } else if (e.key === 'Escape') {
        e.preventDefault();
        setWikiState(null);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [
    canCreateTarget,
    candidates,
    createAndLink,
    enabled,
    insertWikilink,
    parsedQuery.headingPart,
    selectedIndex,
    setWikiState,
    totalRows,
    wikiState,
  ]);

  return {
    wikiState,
    parsedQuery,
    candidates,
    canCreateTarget,
    totalRows,
    selectedIndex,
    setSelectedIndex,
    insertWikilink,
    createAndLink,
  };
}

export function WikilinkSuggestionPopup({ controller }: { controller: WikilinkAutocompleteController }) {
  const {
    wikiState,
    parsedQuery,
    candidates,
    canCreateTarget,
    totalRows,
    selectedIndex,
    setSelectedIndex,
    insertWikilink,
    createAndLink,
  } = controller;

  if (!wikiState || totalRows === 0) return null;

  return (
    <div
      style={{
        top: Math.max(52, Math.min(wikiState.pos.top, window.innerHeight - 260)),
        left: Math.max(12, Math.min(wikiState.pos.left, window.innerWidth - 270)),
      }}
      className="mote-glass mote-pop-in fixed z-50 max-h-64 w-64 overflow-y-auto rounded-[18px] p-1.5 shadow-xl"
    >
      <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
        {wikiState.embed ? 'Embed Note' : 'Link Note'}
        {parsedQuery.headingPart ? ` · #${parsedQuery.headingPart}` : ''}
      </div>
      {candidates.map((n, idx) => (
        <button
          key={n.id}
          ref={(el) => {
            if (idx === selectedIndex && el) el.scrollIntoView?.({ block: 'nearest' });
          }}
          type="button"
          data-active={idx === selectedIndex ? 'true' : undefined}
          onMouseEnter={() => setSelectedIndex(idx)}
          onMouseDown={(e) => {
            e.preventDefault();
            insertWikilink(n.id, n.title || 'Untitled', parsedQuery.headingPart);
          }}
          className={`mote-glass-menu-item block w-full truncate px-2.5 py-1.5 text-left text-xs cursor-pointer ${
            idx === selectedIndex
              ? 'font-medium text-[var(--mote-accent)]'
              : 'hover:text-[var(--mote-accent)]'
          }`}
        >
          {n.title || 'Untitled'}
        </button>
      ))}
      {canCreateTarget && (
        <button
          type="button"
          data-active={selectedIndex === candidates.length ? 'true' : undefined}
          onMouseEnter={() => setSelectedIndex(candidates.length)}
          onMouseDown={(e) => {
            e.preventDefault();
            void createAndLink();
          }}
          className={`mote-glass-menu-item mt-1 flex w-full items-center gap-1.5 border-t border-[var(--mote-border)] px-2.5 py-1.5 text-left text-xs text-[var(--mote-accent)] cursor-pointer ${
            selectedIndex === candidates.length ? 'font-medium' : ''
          }`}
        >
          <FilePlus2 className="h-3.5 w-3.5 shrink-0" />
          <span className="truncate">Create &amp; link “{parsedQuery.notePart}”</span>
        </button>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* /collection Embed Collection Picker & Creator Modal                        */
/* -------------------------------------------------------------------------- */
export function EmbedCollectionModal({
  open,
  defaultName,
  databases,
  editor,
  api,
  refreshWorkspace,
  onToast,
  onClose,
}: {
  open: boolean;
  defaultName: string;
  databases: readonly Database[];
  editor: Editor | null;
  api: MoteApiClient;
  refreshWorkspace: () => Promise<unknown>;
  onToast: (toast: { kind: 'error' | 'success'; message: string }) => void;
  onClose: () => void;
}) {
  const presence = useAnimatedPresence(open, 170);
  const [name, setName] = useState(defaultName);
  const [tpl, setTpl] = useState<'tasks' | 'reading' | 'meetings' | 'blank'>('tasks');

  useEffect(() => {
    if (open) setName(defaultName);
  }, [defaultName, open]);

  if (!presence.mounted) return null;

  const existingCols = databases.filter((d) => !d.deleted_at && !d.hidden_at);

  return (
    <div
      inert={presence.closing || undefined}
      className={`mote-scrim fixed inset-0 z-[75] flex items-center justify-center p-4 ${
        presence.closing ? 'mote-scrim-out' : 'mote-fade-in'
      }`}
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className={`mote-glass-sheet w-full max-w-md rounded-[24px] p-5 text-xs ${
          presence.closing ? 'mote-sheet-out' : 'mote-sheet-in'
        }`}
      >
        <div className="mb-3 flex items-center justify-between">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <Layers className="h-4 w-4 text-[var(--mote-accent)]" />
            Embed Collection
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {existingCols.length > 0 && (
          <div className="mb-4">
            <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
              Existing Collections
            </div>
            <div className="max-h-40 space-y-1 overflow-y-auto">
              {existingCols.map((col) => (
                <button
                  key={col.id}
                  type="button"
                  onClick={() => {
                    editor
                      ?.chain()
                      .focus()
                      .insertContent({
                        type: 'moteCollection',
                        attrs: { collectionId: col.id, databaseId: col.id, title: col.name },
                      })
                      .run();
                    onClose();
                  }}
                  className="flex w-full items-center gap-2 rounded-[10px] bg-black/[0.025] px-3 py-2 text-left transition-colors hover:bg-[var(--mote-accent-soft)] dark:bg-white/[0.035] cursor-pointer"
                >
                  <Layers className="h-3.5 w-3.5 text-indigo-500" />
                  <span className="truncate font-medium">{col.name}</span>
                </button>
              ))}
            </div>
          </div>
        )}

        <div className="border-t border-[var(--mote-border)] pt-3">
          <div className="mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--mote-muted)]">
            Or Create New Collection
          </div>
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Collection name…"
            className="mote-field-pill mb-2.5 h-[34px] w-full px-3.5 text-[12.5px]"
          />
          <div className="mb-3 grid grid-cols-4 gap-1.5">
            {(['tasks', 'reading', 'meetings', 'blank'] as const).map((item) => (
              <button
                key={item}
                type="button"
                onClick={() => setTpl(item)}
                className={`rounded-full border py-1.5 capitalize transition-colors cursor-pointer ${
                  tpl === item
                    ? 'border-[var(--mote-accent)]/40 bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                    : 'border-transparent bg-black/[0.03] hover:bg-[var(--mote-wash-hover)] dark:bg-white/[0.04]'
                }`}
              >
                {item}
              </button>
            ))}
          </div>
          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              className="mote-glass-btn inline-flex h-[30px] items-center rounded-full px-3.5 text-[12px] font-medium cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={async () => {
                try {
                  const created = await api.createCollection({
                    name: name.trim() || 'Untitled Collection',
                    template: tpl === 'blank' ? undefined : tpl,
                  });
                  await refreshWorkspace();
                  editor
                    ?.chain()
                    .focus()
                    .insertContent({
                      type: 'moteCollection',
                      attrs: { collectionId: created.id, databaseId: created.id, title: created.name },
                    })
                    .run();
                  onClose();
                } catch (err) {
                  onToast({
                    kind: 'error',
                    message: `Create collection failed: ${err instanceof Error ? err.message : String(err)}`,
                  });
                }
              }}
              className="mote-glass-accent inline-flex h-[30px] items-center rounded-full px-4 text-[12px] font-medium cursor-pointer"
            >
              Create &amp; Embed
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Rich Link Inspector Popover (Preview, Open in Browser, Copy, Edit, Unlink) */
/* -------------------------------------------------------------------------- */

export interface LinkInspectorState {
  from: number;
  to: number;
  href: string;
  text: string;
  rect: { top: number; bottom: number; left: number; right: number };
  source: 'caret' | 'hover';
  editing: boolean;
}

export interface EditorLinkInspectorController {
  state: LinkInspectorState | null;
  editable: boolean;
  popoverRef: React.RefObject<HTMLDivElement | null>;
  onPopoverMouseEnter: () => void;
  onPopoverMouseLeave: () => void;
  openLink: (hrefOverride?: string) => void;
  copyLink: () => Promise<boolean>;
  startEditing: () => void;
  cancelEditing: () => void;
  saveLink: (nextText: string, nextUrl: string) => void;
  removeLink: () => void;
  close: () => void;
}

function measureLinkRangeRect(
  editor: Editor,
  from: number,
  to: number,
  anchorEl?: HTMLAnchorElement | null,
): { top: number; bottom: number; left: number; right: number } {
  const fromAnchor = anchorEl?.getBoundingClientRect();
  if (fromAnchor && (fromAnchor.width > 0 || fromAnchor.height > 0)) {
    return {
      top: fromAnchor.top,
      bottom: fromAnchor.bottom,
      left: fromAnchor.left,
      right: fromAnchor.right,
    };
  }
  try {
    const probePos = Math.min(from + 1, to);
    const domAt = editor.view.domAtPos(probePos);
    const el =
      domAt.node instanceof HTMLElement ? domAt.node : domAt.node.parentElement;
    const foundAnchor = el?.closest<HTMLAnchorElement>('a[href]');
    const anchorRect = foundAnchor?.getBoundingClientRect();
    if (anchorRect && (anchorRect.width > 0 || anchorRect.height > 0)) {
      return {
        top: anchorRect.top,
        bottom: anchorRect.bottom,
        left: anchorRect.left,
        right: anchorRect.right,
      };
    }
  } catch {
    // fall back to ProseMirror coords below
  }
  const start = safeEditorCoordsAtPos(editor, from);
  const end = safeEditorCoordsAtPos(editor, to);
  return {
    top: Math.min(start.top, end.top),
    bottom: Math.max(start.bottom, end.bottom),
    left: Math.min(start.left, end.left),
    right: Math.max(start.right, end.right),
  };
}

export function useEditorLinkInspector({
  editor,
  suppressed = false,
  openDeepLink,
  onToast,
}: {
  editor: Editor | null;
  suppressed?: boolean;
  openDeepLink?: (url: string) => void;
  onToast?: (toast: { kind: 'info' | 'success' | 'error'; message: string }) => void;
}): EditorLinkInspectorController {
  const [state, setState] = useState<LinkInspectorState | null>(null);
  const stateRef = useRef<LinkInspectorState | null>(null);
  stateRef.current = state;

  const suppressedRef = useRef(suppressed);
  suppressedRef.current = suppressed;

  const openDeepLinkRef = useRef(openDeepLink);
  openDeepLinkRef.current = openDeepLink;

  const onToastRef = useRef(onToast);
  onToastRef.current = onToast;

  const popoverRef = useRef<HTMLDivElement | null>(null);
  const popoverHoveredRef = useRef(false);
  const hoveredAnchorRef = useRef<HTMLAnchorElement | null>(null);
  const hoverOpenTimerRef = useRef<number | null>(null);
  const hoverCloseTimerRef = useRef<number | null>(null);

  const clearHoverTimers = useCallback(() => {
    if (hoverOpenTimerRef.current !== null) {
      window.clearTimeout(hoverOpenTimerRef.current);
      hoverOpenTimerRef.current = null;
    }
    if (hoverCloseTimerRef.current !== null) {
      window.clearTimeout(hoverCloseTimerRef.current);
      hoverCloseTimerRef.current = null;
    }
  }, []);

  const scheduleHoverClose = useCallback(() => {
    if (hoverCloseTimerRef.current !== null) {
      window.clearTimeout(hoverCloseTimerRef.current);
    }
    hoverCloseTimerRef.current = window.setTimeout(() => {
      hoverCloseTimerRef.current = null;
      const cur = stateRef.current;
      if (cur && cur.source === 'hover' && !cur.editing && !popoverHoveredRef.current) {
        setState(null);
      }
    }, 220);
  }, []);

  const syncFromCaret = useCallback(
    (ed: Editor) => {
      if (suppressedRef.current) {
        setState(null);
        return;
      }
      if (stateRef.current?.editing) return;
      const range = resolveActiveLinkRange(ed);
      if (range) {
        clearHoverTimers();
        const rect = measureLinkRangeRect(ed, range.from, range.to);
        setState({
          ...range,
          rect,
          source: 'caret',
          editing: false,
        });
      } else if (stateRef.current?.source === 'caret') {
        setState(null);
      }
    },
    [clearHoverTimers],
  );

  // Immediately hide when suppressed (e.g. selection bubble, slash menu, find bar)
  useEffect(() => {
    if (suppressed) {
      clearHoverTimers();
      hoveredAnchorRef.current = null;
      setState(null);
    }
  }, [suppressed, clearHoverTimers]);

  // Wire TipTap selection/transaction events + DOM hover/click listeners
  useEffect(() => {
    if (!editor || editor.isDestroyed) return;

    const handleSelection = () => syncFromCaret(editor);
    editor.on('selectionUpdate', handleSelection);
    editor.on('transaction', handleSelection);

    let dom: HTMLElement | null = null;
    try {
      dom = editor.view.dom;
    } catch {
      dom = null;
    }

    const resolveFromAnchor = (anchor: HTMLAnchorElement) => {
      try {
        const rawPos = editor.view.posAtDOM(anchor, 0);
        const byPos =
          resolveActiveLinkRange(editor, rawPos) ||
          resolveActiveLinkRange(editor, Math.min(editor.state.doc.content.size, rawPos + 1));
        if (byPos) return byPos;
      } catch {
        // ignore and check fallback below
      }
      const href = anchor.getAttribute('href') || '';
      if (!href) return null;
      return { from: 0, to: 0, href, text: anchor.textContent || href };
    };

    const onClick = (e: MouseEvent) => {
      const anchor = (e.target as HTMLElement | null)?.closest<HTMLAnchorElement>('a[href]');
      if (!anchor) return;
      const href = anchor.getAttribute('href') || '';
      if (!href) return;
      if (e.metaKey || e.ctrlKey || !editor.isEditable) {
        e.preventDefault();
        e.stopPropagation();
        openEditorLinkHref(href, { openDeepLink: openDeepLinkRef.current });
        return;
      }
      // Prevent native navigation in Electron while letting ProseMirror position the caret inside the link
      e.preventDefault();
      queueMicrotask(() => {
        if (!editor.isDestroyed) syncFromCaret(editor);
      });
    };

    const onMouseOver = (e: MouseEvent) => {
      if (suppressedRef.current || stateRef.current?.editing) return;
      const anchor = (e.target as HTMLElement | null)?.closest<HTMLAnchorElement>('a[href]');
      if (!anchor) return;
      if (hoveredAnchorRef.current === anchor) {
        if (hoverCloseTimerRef.current !== null) {
          window.clearTimeout(hoverCloseTimerRef.current);
          hoverCloseTimerRef.current = null;
        }
        return;
      }
      hoveredAnchorRef.current = anchor;
      clearHoverTimers();
      hoverOpenTimerRef.current = window.setTimeout(() => {
        hoverOpenTimerRef.current = null;
        if (editor.isDestroyed || suppressedRef.current || stateRef.current?.editing) return;
        const resolved = resolveFromAnchor(anchor);
        if (!resolved) return;
        const rect = measureLinkRangeRect(editor, resolved.from, resolved.to, anchor);
        setState((cur) => {
          if (cur?.editing) return cur;
          return {
            ...resolved,
            rect,
            source: 'hover',
            editing: false,
          };
        });
      }, 140);
    };

    const onMouseOut = (e: MouseEvent) => {
      const anchor = (e.target as HTMLElement | null)?.closest<HTMLAnchorElement>('a[href]');
      if (!anchor) return;
      if (e.relatedTarget instanceof Node && anchor.contains(e.relatedTarget)) return;
      if (hoveredAnchorRef.current === anchor) {
        hoveredAnchorRef.current = null;
      }
      if (hoverOpenTimerRef.current !== null) {
        window.clearTimeout(hoverOpenTimerRef.current);
        hoverOpenTimerRef.current = null;
      }
      scheduleHoverClose();
    };

    dom?.addEventListener('click', onClick);
    dom?.addEventListener('mouseover', onMouseOver);
    dom?.addEventListener('mouseout', onMouseOut);

    return () => {
      clearHoverTimers();
      hoveredAnchorRef.current = null;
      editor.off('selectionUpdate', handleSelection);
      editor.off('transaction', handleSelection);
      dom?.removeEventListener('click', onClick);
      dom?.removeEventListener('mouseover', onMouseOver);
      dom?.removeEventListener('mouseout', onMouseOut);
    };
  }, [editor, clearHoverTimers, scheduleHoverClose, syncFromCaret]);

  // Outside click, Escape key, and scroll tracking while open
  useEffect(() => {
    if (!state) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (popoverRef.current?.contains(target)) return;
      try {
        if (editor && !editor.isDestroyed && editor.view.dom.contains(target)) return;
      } catch {
        // ignore
      }
      setState(null);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      const cur = stateRef.current;
      if (!cur) return;
      e.preventDefault();
      e.stopPropagation();
      if (cur.editing) {
        setState({ ...cur, editing: false });
      } else {
        setState(null);
      }
      editor?.commands.focus();
    };
    const onScroll = () => {
      const cur = stateRef.current;
      if (!cur || !editor || editor.isDestroyed) return;
      if (cur.source === 'hover' && !cur.editing) {
        setState(null);
        return;
      }
      const nextRect = measureLinkRangeRect(editor, cur.from, cur.to);
      if (nextRect.bottom < 48 || nextRect.top > window.innerHeight - 24) {
        setState(null);
      } else {
        setState((prev) => (prev ? { ...prev, rect: nextRect } : null));
      }
    };
    window.addEventListener('mousedown', onMouseDown);
    window.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      window.removeEventListener('mousedown', onMouseDown);
      window.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [editor, Boolean(state)]);

  const openLink = useCallback((hrefOverride?: string) => {
    const target = hrefOverride ?? stateRef.current?.href ?? '';
    openEditorLinkHref(target, { openDeepLink: openDeepLinkRef.current });
  }, []);

  const copyLink = useCallback(async (): Promise<boolean> => {
    const href = stateRef.current?.href;
    if (!href) return false;
    try {
      await navigator.clipboard?.writeText(href);
      onToastRef.current?.({ kind: 'success', message: 'Link copied' });
      return true;
    } catch {
      return false;
    }
  }, []);

  const startEditing = useCallback(() => {
    clearHoverTimers();
    setState((prev) => (prev ? { ...prev, editing: true } : null));
  }, [clearHoverTimers]);

  const cancelEditing = useCallback(() => {
    setState((prev) => (prev ? { ...prev, editing: false } : null));
    editor?.commands.focus();
  }, [editor]);

  const removeLink = useCallback(() => {
    const cur = stateRef.current;
    if (!editor || editor.isDestroyed || !cur) return;
    const linkType = editor.state.schema.marks.link;
    if (!linkType) return;
    if (cur.to > cur.from) {
      const tr = editor.state.tr.removeMark(cur.from, cur.to, linkType);
      editor.view.dispatch(tr);
    } else {
      editor.chain().focus().extendMarkRange('link').unsetLink().run();
    }
    setState(null);
    editor.commands.focus();
  }, [editor]);

  const saveLink = useCallback(
    (nextTextRaw: string, nextUrlRaw: string) => {
      const cur = stateRef.current;
      if (!editor || editor.isDestroyed || !cur) return;
      const linkType = editor.state.schema.marks.link;
      if (!linkType) return;

      const normalizedHref = normalizeEditorLinkHref(nextUrlRaw);
      if (!normalizedHref) {
        removeLink();
        return;
      }

      const nextText = nextTextRaw.trim() || normalizedHref;
      const docSize = editor.state.doc.content.size;
      const from = Math.max(0, Math.min(cur.from, docSize));
      const to = Math.max(from, Math.min(cur.to, docSize));

      if (to > from) {
        const probePos = Math.min(from + 1, to);
        const preservedMarks = editor.state.doc
          .resolve(probePos)
          .marks()
          .filter((m) => m.type !== linkType);
        const linkMark = linkType.create({ href: normalizedHref });
        const tr = editor.state.tr;
        if (nextText !== cur.text) {
          tr.replaceWith(from, to, editor.state.schema.text(nextText, [...preservedMarks, linkMark]));
        } else {
          tr.removeMark(from, to, linkType).addMark(from, to, linkMark);
        }
        editor.view.dispatch(tr);
        const nextTo = from + nextText.length;
        const rect = measureLinkRangeRect(editor, from, nextTo);
        setState({
          from,
          to: nextTo,
          href: normalizedHref,
          text: nextText,
          rect,
          source: 'caret',
          editing: false,
        });
      } else {
        editor.chain().focus().extendMarkRange('link').setLink({ href: normalizedHref }).run();
        setState(null);
      }
    },
    [editor, removeLink],
  );

  const onPopoverMouseEnter = useCallback(() => {
    popoverHoveredRef.current = true;
    if (hoverCloseTimerRef.current !== null) {
      window.clearTimeout(hoverCloseTimerRef.current);
      hoverCloseTimerRef.current = null;
    }
  }, []);

  const onPopoverMouseLeave = useCallback(() => {
    popoverHoveredRef.current = false;
    scheduleHoverClose();
  }, [scheduleHoverClose]);

  const close = useCallback(() => {
    clearHoverTimers();
    setState(null);
  }, [clearHoverTimers]);

  return {
    state,
    editable: Boolean(editor?.isEditable),
    popoverRef,
    onPopoverMouseEnter,
    onPopoverMouseLeave,
    openLink,
    copyLink,
    startEditing,
    cancelEditing,
    saveLink,
    removeLink,
    close,
  };
}

export function LinkInspectorPopover({
  controller,
}: {
  controller: EditorLinkInspectorController;
}) {
  const { state, editable, popoverRef } = controller;
  const [textDraft, setTextDraft] = useState('');
  const [urlDraft, setUrlDraft] = useState('');
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (state?.editing) {
      setTextDraft(state.text);
      setUrlDraft(state.href);
    }
  }, [state?.editing, state?.from, state?.to, state?.href, state?.text]);

  useEffect(() => {
    setCopied(false);
  }, [state?.href, state?.from]);

  if (!state) return null;

  const preview = formatLinkPreviewLabel(state.href);
  const popWidth = state.editing ? 320 : 360;
  const popHeight = state.editing ? 166 : 38;
  const viewportW = typeof window !== 'undefined' ? window.innerWidth : 1200;
  const viewportH = typeof window !== 'undefined' ? window.innerHeight : 800;

  const fitsBelow = state.rect.bottom + 8 + popHeight <= viewportH - 12;
  const top = fitsBelow
    ? Math.max(52, state.rect.bottom + 8)
    : Math.max(52, state.rect.top - popHeight - 8);
  const left = Math.max(12, Math.min(viewportW - popWidth - 12, state.rect.left));

  if (state.editing) {
    return (
      <div
        ref={popoverRef}
        data-testid="editor-link-inspector"
        style={{ top, left }}
        onMouseEnter={controller.onPopoverMouseEnter}
        onMouseLeave={controller.onPopoverMouseLeave}
        className="mote-glass-popover mote-pop-in mote-no-print fixed z-40 w-[min(324px,calc(100vw-24px))] rounded-[18px] p-3.5 text-[12px]"
      >
        <div className="space-y-2.5">
          <label className="block">
            <span className="mb-1 block pl-1 text-[11px] font-medium text-[var(--mote-muted)]">Text</span>
            <div className="mote-field-pill flex h-[32px] items-center px-3">
              <input
                value={textDraft}
                aria-label="Link text"
                placeholder="Display text"
                onChange={(e) => setTextDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    controller.saveLink(textDraft, urlDraft);
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    e.stopPropagation();
                    controller.cancelEditing();
                  }
                }}
                className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
              />
            </div>
          </label>
          <label className="block">
            <span className="mb-1 block pl-1 text-[11px] font-medium text-[var(--mote-muted)]">URL</span>
            <div className="mote-field-pill flex h-[32px] items-center gap-1.5 px-3">
              <Link2 className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
              <input
                autoFocus
                value={urlDraft}
                aria-label="Link URL"
                placeholder="https://example.com"
                onFocus={(e) => e.currentTarget.select()}
                onChange={(e) => setUrlDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    controller.saveLink(textDraft, urlDraft);
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    e.stopPropagation();
                    controller.cancelEditing();
                  }
                }}
                className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
              />
            </div>
          </label>
        </div>

        <div className="mt-3 flex items-center justify-between gap-2">
          <div className="flex items-center gap-1">
            {urlDraft.trim() && (
              <button
                type="button"
                title="Open link in browser"
                aria-label="Open link in browser"
                onClick={() => controller.openLink(urlDraft)}
                className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <ExternalLink className="h-3.5 w-3.5" />
              </button>
            )}
            <button
              type="button"
              title="Remove link"
              aria-label="Remove link"
              onClick={controller.removeLink}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-red-500 transition-colors hover:bg-red-500/10 cursor-pointer"
            >
              <Unlink className="h-3.5 w-3.5" />
            </button>
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={controller.cancelEditing}
              className="mote-glass-btn inline-flex h-[26px] items-center rounded-full px-3 text-[11.5px] font-medium cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={() => controller.saveLink(textDraft, urlDraft)}
              className="mote-glass-accent inline-flex h-[26px] items-center rounded-full px-3.5 text-[11.5px] font-medium cursor-pointer"
            >
              Save
            </button>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      ref={popoverRef}
      data-testid="editor-link-inspector"
      style={{ top, left }}
      onMouseDown={(e) => e.preventDefault()}
      onMouseEnter={controller.onPopoverMouseEnter}
      onMouseLeave={controller.onPopoverMouseLeave}
      className="mote-glass-popover mote-pop-in mote-no-print fixed z-40 flex h-[38px] max-w-[min(420px,calc(100vw-24px))] items-center gap-1 rounded-full px-1.5 text-[12px]"
    >
      <button
        type="button"
        title={`Open ${preview.full} (${modKey('CmdOrCtrl+Click')})`}
        aria-label={`Open link ${preview.full}`}
        onClick={() => controller.openLink()}
        className="flex h-[28px] min-w-0 max-w-[248px] items-center gap-1.5 rounded-full px-2.5 text-left transition-colors hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        {preview.isDeepLink ? (
          <FileText className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
        ) : preview.isMail ? (
          <Mail className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
        ) : (
          <Globe className="h-3.5 w-3.5 shrink-0 text-[var(--mote-accent)]" />
        )}
        <span className="truncate font-medium text-[var(--mote-fg)]">{preview.host}</span>
        {preview.path && <span className="truncate text-[var(--mote-muted)]">{preview.path}</span>}
        <ExternalLink className="h-3 w-3 shrink-0 text-[var(--mote-muted)]" />
      </button>

      <span className="h-[14px] w-px shrink-0 bg-[var(--mote-border)]" />

      <button
        type="button"
        title={copied ? 'Copied' : 'Copy link'}
        aria-label="Copy link"
        onClick={() => {
          void controller.copyLink().then((ok) => {
            if (ok) {
              setCopied(true);
              window.setTimeout(() => setCopied(false), 1400);
            }
          });
        }}
        className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        {copied ? <Check className="h-3.5 w-3.5 text-emerald-500" /> : <Copy className="h-3.5 w-3.5" />}
      </button>

      {editable && (
        <>
          <button
            type="button"
            title="Edit link"
            aria-label="Edit link"
            onClick={controller.startEditing}
            className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <Pencil className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title="Remove link"
            aria-label="Remove link"
            onClick={controller.removeLink}
            className="inline-flex h-[26px] w-[26px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] transition-colors hover:bg-red-500/10 hover:text-red-500 cursor-pointer"
          >
            <Unlink className="h-3.5 w-3.5" />
          </button>
        </>
      )}
    </div>
  );
}

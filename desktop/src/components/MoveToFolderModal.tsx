import { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { Folder, FolderInput, Home, Search, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { SYS_FOLDER_INBOX_ID, SYS_FOLDER_SKILLS_ID } from '../types/mote';

export function MoveToFolderModal({
  title,
  currentFolderId,
  excludeFolderId,
  onSelectFolder,
  onClose,
}: {
  title: string;
  currentFolderId?: string | null;
  excludeFolderId?: string | null;
  onSelectFolder: (folderId: string | null) => Promise<void>;
  onClose: () => void;
}) {
  const { workspace } = useWorkspace();
  const [query, setQuery] = useState('');
  const [sel, setSel] = useState(0);

  const options = useMemo(() => {
    const q = query.trim().toLowerCase();
    const allFolders = (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden);
    const parentMap = new Map(allFolders.map((f) => [f.id, f.parent_id]));
    const inSkillsSubtree = (id: string) => {
      let cur: string | null | undefined = id;
      let guard = 0;
      while (cur && guard++ < 32) {
        if (cur === SYS_FOLDER_SKILLS_ID) return true;
        cur = parentMap.get(cur) ?? null;
      }
      return false;
    };
    const folders = allFolders.filter(
      (f) => f.id !== excludeFolderId && f.id !== SYS_FOLDER_INBOX_ID && !inSkillsSubtree(f.id),
    );
    const byId = new Map(folders.map((f) => [f.id, f]));
    const fullPath = (id: string) => {
      const parts: string[] = [];
      let cur = byId.get(id);
      const seen = new Set<string>();
      while (cur && !seen.has(cur.id)) {
        seen.add(cur.id);
        parts.unshift(cur.name);
        cur = cur.parent_id ? byId.get(cur.parent_id) : undefined;
      }
      return parts.join(' / ');
    };

    const list: Array<{ id: string | null; label: string }> = [
      { id: null, label: 'Workspace Root' },
      ...folders.map((f) => ({ id: f.id, label: fullPath(f.id) })),
    ];
    return q ? list.filter((o) => o.label.toLowerCase().includes(q)) : list;
  }, [excludeFolderId, query, workspace?.folders]);

  useEffect(() => {
    setSel(0);
  }, [query]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      } else if (e.key === 'ArrowDown' && options.length > 0) {
        e.preventDefault();
        setSel((i) => (i + 1) % options.length);
      } else if (e.key === 'ArrowUp' && options.length > 0) {
        e.preventDefault();
        setSel((i) => (i - 1 + options.length) % options.length);
      } else if (e.key === 'Enter' && options[sel]) {
        e.preventDefault();
        void onSelectFolder(options[sel].id).then(onClose).catch(() => {});
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose, onSelectFolder, options, sel]);

  return createPortal(
    <div className="mote-scrim mote-fade-in fixed inset-0 z-[80] flex items-center justify-center p-4" onClick={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        onClick={(e) => e.stopPropagation()}
        className="mote-glass-sheet mote-sheet-in w-full max-w-sm rounded-[24px] p-5 text-xs"
      >
        <div className="mb-3 flex items-center justify-between">
          <div className="flex items-center gap-2 text-[14px] font-semibold">
            <FolderInput className="h-4 w-4 text-[var(--mote-accent)]" />
            <span className="truncate">{title}</span>
          </div>
          <button type="button" onClick={onClose} className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="mote-field-pill mb-2.5 flex h-[34px] items-center gap-2 px-3">
          <Search className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Filter folders…"
            className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
          />
          {query && (
            <button
              type="button"
              aria-label="Clear filter"
              onClick={() => setQuery('')}
              className="inline-flex h-[18px] w-[18px] shrink-0 items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
            >
              <X className="h-3 w-3" />
            </button>
          )}
        </div>

        <div className="max-h-60 space-y-0.5 overflow-y-auto">
          {options.length === 0 ? (
            <div className="py-6 text-center text-[12px] text-[var(--mote-muted)]">
              No folders matching “{query.trim()}”
            </div>
          ) : (
            options.map((opt, idx) => {
              const isCurrent = (currentFolderId ?? null) === opt.id;
              return (
                <button
                  key={opt.id ?? '__root'}
                  type="button"
                  data-active={idx === sel ? 'true' : undefined}
                  onMouseEnter={() => setSel(idx)}
                  onClick={() => void onSelectFolder(opt.id).then(onClose).catch(() => {})}
                  className={`mote-glass-menu-item flex w-full items-center justify-between px-2.5 py-2 text-left text-[12.5px] cursor-pointer ${
                    idx === sel ? 'font-medium text-[var(--mote-accent)]' : 'text-[var(--mote-fg)]'
                  }`}
                >
                  <span className="inline-flex min-w-0 items-center gap-2">
                    {opt.id === null ? <Home className="h-3.5 w-3.5 shrink-0" /> : <Folder className="h-3.5 w-3.5 shrink-0" />}
                    <span className="truncate">{opt.label}</span>
                  </span>
                  {isCurrent && <span className="text-[10px] opacity-65">Current</span>}
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}

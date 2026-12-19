import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown, FileText, FolderOpen } from 'lucide-react';
import type { AppRoute, FolderInfo, NoteSummary } from '../types/mote';

export interface SkillBundleFileEntry {
  id: string;
  relPath: string;
  title: string;
}

export function computeSkillBundleFiles(
  skillBundleFolder: FolderInfo | null,
  folders: readonly FolderInfo[] | undefined,
  notes: readonly NoteSummary[] | undefined,
): SkillBundleFileEntry[] {
  if (!skillBundleFolder || !notes || !folders) return [];

  const prefixByFolder = new Map<string, string>([[skillBundleFolder.id, '']]);
  let grew = true;
  while (grew) {
    grew = false;
    for (const f of folders) {
      if (f.deleted_at || !f.parent_id) continue;
      if (prefixByFolder.has(f.parent_id) && !prefixByFolder.has(f.id)) {
        const parentPrefix = prefixByFolder.get(f.parent_id) || '';
        prefixByFolder.set(f.id, `${parentPrefix}${f.name}/`);
        grew = true;
      }
    }
  }

  const list: SkillBundleFileEntry[] = [];
  for (const n of notes) {
    if (n.deleted_at || n.database_id || !n.folder_id) continue;
    const prefix = prefixByFolder.get(n.folder_id);
    if (prefix === undefined) continue;
    const name = n.title || 'Untitled';
    list.push({ id: n.id, relPath: `${prefix}${name}`, title: name });
  }
  list.sort((a, b) => {
    const aMain = a.relPath.toLowerCase() === 'skill.md';
    const bMain = b.relPath.toLowerCase() === 'skill.md';
    if (aMain !== bMain) return aMain ? -1 : 1;
    return a.relPath.localeCompare(b.relPath);
  });
  return list;
}

export function SkillBundleBreadcrumb({
  folder,
  files,
  activeNoteId,
  onNavigate,
}: {
  folder: FolderInfo;
  files: readonly SkillBundleFileEntry[];
  activeNoteId: string;
  onNavigate: (route: AppRoute) => void;
}) {
  const [menuPos, setMenuPos] = useState<{ top: number; left: number } | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    setMenuPos(null);
  }, [activeNoteId]);

  useEffect(() => {
    if (!menuPos) return;
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node;
      if (menuRef.current?.contains(t) || triggerRef.current?.contains(t)) return;
      setMenuPos(null);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setMenuPos(null);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [menuPos]);

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        data-testid="skill-bundle-switcher"
        title={`Switch files in ${folder.name} skill bundle`}
        onClick={(e) => {
          const rect = e.currentTarget.getBoundingClientRect();
          setMenuPos((prev) =>
            prev
              ? null
              : {
                  top: rect.bottom + 8,
                  left: Math.max(12, Math.min(rect.left, window.innerWidth - 260)),
                },
          );
        }}
        className={`inline-flex max-w-[140px] items-center gap-1 rounded-full px-1.5 py-0.5 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer ${
          menuPos ? 'bg-[var(--mote-wash-hover)] text-[var(--mote-fg)]' : ''
        }`}
      >
        <span className="truncate">{folder.name}</span>
        <ChevronDown className={`h-3 w-3 shrink-0 opacity-65 transition-transform ${menuPos ? 'rotate-180' : ''}`} />
      </button>
      {menuPos &&
        createPortal(
          <div
            ref={menuRef}
            data-testid="skill-bundle-menu"
            style={{ top: menuPos.top, left: menuPos.left }}
            className="mote-glass-popover mote-pop-in fixed z-[80] w-[248px] rounded-[16px] p-1.5 text-[12.5px] text-[var(--mote-fg)]"
          >
            <div className="flex items-center justify-between px-2.5 py-1 text-[11px] font-medium text-[var(--mote-muted)]">
              <span className="truncate">{folder.name}</span>
              <span className="shrink-0 tabular-nums">{files.length} files</span>
            </div>
            <div className="max-h-[240px] space-y-0.5 overflow-y-auto py-0.5">
              {files.map((bf) => {
                const active = bf.id === activeNoteId;
                return (
                  <button
                    key={bf.id}
                    type="button"
                    onClick={() => {
                      setMenuPos(null);
                      if (!active) onNavigate({ kind: 'note', noteId: bf.id });
                    }}
                    className={`flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 text-left transition-colors cursor-pointer ${
                      active
                        ? 'bg-[var(--mote-accent-soft)] font-medium text-[var(--mote-accent)]'
                        : 'text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)]'
                    }`}
                  >
                    <FileText className="h-3.5 w-3.5 shrink-0 opacity-70" />
                    <span className="min-w-0 flex-1 truncate">{bf.relPath}</span>
                    {active && <Check className="h-3.5 w-3.5 shrink-0" />}
                  </button>
                );
              })}
            </div>
            <div className="mt-1 border-t border-[var(--mote-border)] pt-1">
              <button
                type="button"
                data-testid="skill-bundle-open-folder"
                onClick={() => {
                  setMenuPos(null);
                  onNavigate({ kind: 'home', folderId: folder.id });
                }}
                className="flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 text-left text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                <FolderOpen className="h-3.5 w-3.5 shrink-0" />
                <span>Open bundle folder</span>
              </button>
            </div>
          </div>,
          document.body,
        )}
    </>
  );
}
